package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// All aliases name one setup allocation. The captured cell and a
// register holding its contents need no separate snapshot slots as
// long as no operation can replace the map itself.
type table struct {
	id       int
	local    *ssa.MakeMap
	typ      *types.Map
	targets  *origins
	capacity int
	iter     bool
	base     int
	keys     []constant.Value
	mask     uint64
}

func newTable(fn *ssa.Function, x *ssa.MakeMap, id int) *table {
	t := x.Type().Underlying().(*types.Map)
	if p, ok := t.Elem().(*types.Pointer); ok && scalar(t.Key()) && scalar(p.Elem()) {
		return &table{id: id, typ: t, targets: new(origins)}
	}
	if !scalar(t.Key()) || !scalar(t.Elem()) {
		fail(fn, x, "need a map with scalar keys and values or pointers to setup array elements")
	}
	return &table{id: id, typ: t}
}

func (s *setup) makeTable(x *ssa.MakeMap) {
	if s.tables == nil {
		s.tables = make(map[int]*table)
	}
	id := len(s.types)
	s.fields[x] = id
	m := newTable(s.root, x, id)
	s.types = append(s.types, m.typ)
	s.tables[id] = m
	s.edges = s.edges || m.targets != nil
}

func (s *setup) setupTable(ins ssa.Instruction, v ssa.Value) *table {
	id, ok := s.fields[v]
	if !ok || s.tables[id] == nil {
		fail(s.root, ins, "need a map allocated during setup")
	}
	return s.tables[id]
}

func (s *setup) bindTable(x *ssa.Store) {
	if _, ok := x.Addr.(*ssa.Alloc); !ok {
		fail(s.root, x, "need direct map cell")
	}
	if _, set := s.fields[x.Addr]; set {
		fail(s.root, x, "reassigned map cell")
	}
	s.fields[x.Addr] = s.setupTable(x, x.Val).id
}

func (s *setup) populateTable(x *ssa.MapUpdate) {
	m := s.setupTable(x, x.Map)
	m.reserve(s.root, x, 1)
	var value string
	if m.targets != nil {
		r, ok := s.views.values[x.Value]
		if !ok || !r.element {
			fail(s.root, x, "need an address into a setup array")
		}
		m.targets.include(r.initial())
		value = Fragment("@packSSA(@addrSSA{base:%d,off:%d})", r.field, r.low)
	} else {
		value = s.expr(x, x.Value)
	}
	s.initCode = append(s.initCode, fmt.Sprintf("m.Initial.W%d.put(%s,%s)", m.id, s.expr(x, x.Key), value))
}

const tableBudget = 1024

func (m *table) reserve(fn *ssa.Function, at ssa.Instruction, n int) {
	if n > tableBudget-m.capacity {
		fail(fn, at, "map exceeds fixed layout budget")
	}
	m.capacity += n
}

// A head test runs once more than the body. Omit that extra slot only
// when the header cannot insert a key, even through an expanded call.
// A tail test already ran the body on the last trip.
func (edge backEdge) mapTrips() (int, bool) {
	c := edge.counter()
	n, ok := staticIndex(c.limit)
	if !ok || n > tableBudget {
		return n, ok
	}
	n -= c.start
	if c.headTest {
		for _, ins := range edge.head.Instrs {
			switch ins.(type) {
			case *ssa.Phi, *ssa.DebugRef, *ssa.BinOp, *ssa.If:
			default:
				return n + 1, true
			}
		}
	}
	return max(1, n), true
}

// MapLoopTrips bounds the visits to block due to the loop closed by
// tail -> head. An unrelated loop contributes a factor of one.
func MapLoopTrips(tail, head, block *ssa.BasicBlock) (int, bool) {
	edge := backEdge{tail: tail, head: head, from: tail, to: head}
	if !edge.walk(func(*ssa.BasicBlock) {})[block] {
		return 1, true
	}
	return edge.mapTrips()
}

// Size tables before computing iterator bounds. Only use constant
// counting loops here. A bound based on a map's capacity could depend
// on the very insertion we are sizing. A pause only bounds the work
// per resume, not the number of keys inserted across all resumes.
func (b *body) mapVisits() map[*ssa.MapUpdate]int {
	visits := make(map[*ssa.MapUpdate]int)
	for _, edge := range b.loops {
		n, ok := edge.mapTrips()
		edge.walk(func(block *ssa.BasicBlock) {
			for _, ins := range block.Instrs {
				x, update := ins.(*ssa.MapUpdate)
				if !update {
					continue
				}
				if _, fixed := x.Key.(*ssa.Const); fixed {
					continue
				}
				if !ok {
					fail(b.fn, x, "map insertion needs a fixed loop bound")
				}
				count := max(1, visits[x])
				if n > tableBudget/count {
					fail(b.fn, x, "map exceeds fixed layout budget")
				}
				visits[x] = count * n
			}
		})
	}
	return visits
}

func (e *emitter) planTables(b *body) {
	if len(e.tables) == 0 && !slices.ContainsFunc(b.code, func(ins ssa.Instruction) bool { _, ok := ins.(*ssa.MakeMap); return ok }) {
		return
	}
	visits := b.mapVisits()
	refs := make(map[ssa.Value]*table)
	for v, id := range b.captures {
		if m := e.tables[id]; m != nil {
			refs[v] = m
		}
	}
	b.tables = make(map[ssa.Instruction]*table)
	for _, ins := range b.code {
		var m *table
		write := false
		switch x := ins.(type) {
		case *ssa.MakeMap:
			if b.end == 0 || e.lanes != nil {
				fail(b.fn, x, "need an actor-local map outside lanes")
			}
			m = newTable(b.fn, x, len(e.privateTables))
			if m.targets != nil {
				fail(b.fn, x, "need scalar entries in a private map")
			}
			m.local = x
			e.privateTables = append(e.privateTables, m)
			refs[x] = m
		case *ssa.UnOp:
			if t := refs[x.X]; t != nil && x.Op == token.MUL {
				refs[x] = t
				if e.sharedMemory && b.end != 0 {
					b.tables[x] = t
				} else {
					b.omit[x] = true
				}
				continue
			}
		case *ssa.ChangeType:
			if t := refs[x.X]; t != nil && types.Identical(x.Type().Underlying(), t.typ) {
				refs[x] = t
				b.omit[x] = true
				continue
			}
		case *ssa.MapUpdate:
			m, write = refs[x.Map], true
			if m != nil {
				count := max(1, visits[x])
				if m.local == nil {
					workers := b.end - b.first
					if workers > tableBudget/count {
						fail(b.fn, x, "map exceeds fixed layout budget")
					}
					count *= workers
				}
				m.reserve(b.fn, x, count)
			}
		case *ssa.Range:
			m = refs[x.X]
			if m != nil {
				m.iter = true
			}
		case *ssa.Next:
			if r, ok := x.Iter.(*ssa.Range); ok && !x.IsString {
				m = b.tables[r]
			}
		case *ssa.Lookup:
			m = refs[x.X]
		case *ssa.Call:
			if b.results[x] != nil {
				// An expanded helper now reads only its return slot.
				continue
			}
			switch builtin(x) {
			case "delete", "clear":
				write = true
				fallthrough
			case "len":
				m = refs[x.Call.Args[0]]
			}
		}
		if m == nil {
			for _, arg := range ins.Operands(nil) {
				if refs[*arg] != nil {
					fail(b.fn, ins, "unsupported use of map")
				}
			}
			continue
		}
		if m.targets != nil {
			m.checkPointers(b, ins)
		}
		if write && b.end == 0 {
			fail(b.fn, ins, "map mutation in check")
		}
		b.tables[ins] = m
		if key := tableKey(ins); key != nil && len(m.keys) < 64 && m.keyIndex(key) < 0 {
			m.keys = append(m.keys, key)
		}
	}
	for _, read := range b.mapChecks {
		if !b.initialLookup(read) {
			fail(b.fn, read, "map operand needs a runtime order check")
		}
	}
}

// planTables rejects any assignment to the captured map variable.
// For an entry, prove separately that both reads see the setup value.
func (p *expansion) fixedMapOperand(read ssa.Instruction) bool {
	if len(p.e.tables) == 0 || p.end == 0 || p.e.sharedMemory {
		return false
	}
	switch x := read.(type) {
	case *ssa.UnOp:
		id, ok := p.captures[x.X]
		return ok && x.Op == token.MUL && p.e.tables[id] != nil
	case *ssa.Lookup:
		if _, ok := x.Index.(*ssa.Const); !ok || len(p.e.labels) != 1 {
			return false
		}
		p.mapChecks = append(p.mapChecks, x)
		return true
	}
	return false
}

// Inspect the expanded predecessors, including helper bodies and
// loop back edges. A delete after the read on a one-way path is safe.
func (b *body) initialLookup(read *ssa.Lookup) bool {
	m := b.tables[read]
	if m == nil || m.local != nil {
		return false
	}
	seen := map[*ssa.BasicBlock]bool{}
	var clean func(*ssa.BasicBlock, int) bool
	clean = func(block *ssa.BasicBlock, end int) bool {
		for _, ins := range block.Instrs[:end] {
			if b.tables[ins] != m {
				continue
			}
			switch x := ins.(type) {
			case *ssa.Lookup, *ssa.Range, *ssa.Next:
				continue
			case *ssa.Call:
				if builtin(x) == "len" {
					continue
				}
			}
			return false
		}
		for _, pred := range block.Preds {
			if !seen[pred] {
				seen[pred] = true
				if !clean(pred, len(pred.Instrs)) {
					return false
				}
			}
		}
		return true
	}
	for _, block := range b.blocks {
		if i := slices.Index(block.Instrs, ssa.Instruction(read)); i >= 0 {
			return clean(block, i)
		}
	}
	return false
}

// A map occupies one comparable journal part. Keep keys ordered and
// zero the vacated tail on deletion so insertion order and old values
// cannot distinguish two otherwise equal snapshots.
func (m *table) code(e *emitter) {
	cursor := ""
	if m.iter {
		cursor = m.cursor()
	}
	k := m.typ.Key().(*types.Basic)
	EmitTable(e.line, m.name(), cursor, k.String(), e.storedType(m.typ.Elem()), k.Info()&types.IsBoolean != 0, m.capacity)
}

// EmitTable writes a sorted, comparable map and an optional iterator.
// The caller bounds the number of distinct keys across every schedule.
func EmitTable(line func(string, ...any), t, cursor, k, v string, boolean bool, capacity int) {
	line("type %s struct{n int; keys [%d]%s; values [%d]%s}", t, capacity, k, capacity, v)
	line("func(m *%s)find(k %s)(int,bool){", t, k)
	less := "m.keys[i]<k"
	if boolean {
		less = "!m.keys[i] && k"
	}
	line("i:=0;for i<m.n && %s{i++}", less)
	line("return i,i<m.n && m.keys[i]==k}")
	line("func(m *%s)get(k %s)(v %s,ok bool){", t, k, v)
	line("i,ok:=m.find(k);if ok{v=m.values[i]};return}")
	line("func(m *%s)put(k %s,v %s){", t, k, v)
	line("i,ok:=m.find(k);if !ok{")
	line("m.n++")
	line("copy(m.keys[i+1:m.n],m.keys[i:])")
	line("copy(m.values[i+1:m.n],m.values[i:])")
	line("m.keys[i]=k}")
	line("m.values[i]=v}")
	line("func(m *%s)remove(k %s){", t, k)
	line("i,ok:=m.find(k);if !ok{return}")
	line("m.n--")
	line("copy(m.keys[i:m.n],m.keys[i+1:])")
	line("copy(m.values[i:m.n],m.values[i+1:])")
	// Only the old last slot has become unused. The rest of the
	// reserved capacity is already zero, even on a sparse table.
	line("clear(m.keys[m.n:m.n+1])")
	line("clear(m.values[m.n:m.n+1])}")
	if cursor == "" {
		return
	}
	// Range freezes the key list only. A resumed Next must see the
	// current value of a key and skip keys that have disappeared.
	line("type %s struct{keys [%d]%s; n,i int}", cursor, capacity, k)
	line("func(m *%s)next(it *%s)(ok bool,k %s,v %s){", t, cursor, k, v)
	line("for it.i<it.n{key:=it.keys[it.i];it.i++;if val,found:=m.get(key);found{return true,key,val}};return}")
}

func tableTuple(v ssa.Value) bool {
	switch x := v.(type) {
	case *ssa.Lookup:
		return x.CommaOk
	case *ssa.Next:
		return !x.IsString
	}
	return false
}

func (m *table) ident(prefix string) string {
	if m.local != nil {
		return Fragment("@%sprivateMap%dSSA", prefix, m.id)
	}
	return Fragment("@%stable%dSSA", prefix, m.id)
}

func (m *table) name() string   { return m.ident("") }
func (m *table) cursor() string { return m.ident("iter") }

func (m *table) lower(e *emitter, l *layout, g *gate, ins ssa.Instruction, arg func(ssa.Value) string) {
	mask := m.mask
	target := fmt.Sprintf("s.W%d", m.id)
	if m.local != nil {
		target = arg(m.local)
	} else if key := tableKey(ins); key != nil {
		mask = 1 << m.id
		if i := m.keyIndex(key); i >= 0 {
			mask = 1 << (m.base + i)
		}
	}
	g.read |= mask
	switch x := ins.(type) {
	case *ssa.MakeMap:
		e.line("%s=%s{}", target, m.name())
	case *ssa.Range:
		e.line("%s=%s{keys:%s.keys,n:%s.n}", arg(x), m.cursor(), target, target)
	case *ssa.Next:
		e.line("%[1]s.ok,%[1]s.key,%[1]s.value= %[2]s.next(&%[3]s)", arg(x), target, arg(x.Iter))
	case *ssa.Lookup:
		if m.targets != nil {
			name := arg(x)
			e.line("a%s,_=%s.get(%s)", name, target, arg(x.Index))
			l.decode(e, x, name, pattern("@unpackSSA(a")+name+")")
			return
		}
		dst := arg(x) + ",_"
		if x.CommaOk {
			dst = arg(x) + ".value," + arg(x) + ".ok"
		}
		e.line("%s=%s.get(%s)", dst, target, arg(x.Index))
	case *ssa.MapUpdate:
		g.write |= mask
		e.line("%s.put(%s,%s)", target, arg(x.Key), arg(x.Value))
	case *ssa.Call:
		switch builtin(x) {
		case "len":
			e.line("%s=%s.n", arg(x), target)
		case "delete":
			g.write |= mask
			e.line("%s.remove(%s)", target, arg(x.Call.Args[1]))
		case "clear":
			g.write |= mask
			e.line("%s=%s{}", target, m.name())
		}
	}
}

func tableKey(ins ssa.Instruction) constant.Value {
	var key ssa.Value
	switch x := ins.(type) {
	case *ssa.Lookup:
		key = x.Index
	case *ssa.MapUpdate:
		key = x.Key
	case *ssa.Call:
		if builtin(x) == "delete" {
			key = x.Call.Args[1]
		}
	}
	if c, ok := key.(*ssa.Const); ok {
		return c.Value
	}
	return nil
}

func (m *table) keyIndex(key constant.Value) int {
	for i, k := range m.keys {
		if constant.Compare(k, token.EQL, key) {
			return i
		}
	}
	return -1
}

// Reads and writes of different keys commute. Assign spare resource
// bits to known keys. Other constants share the table's own bit and
// operations on unknown keys, length or iteration use the entire mask.
func (e *emitter) tableKeys() {
	if len(e.tables) == 0 {
		return
	}
	// The collector and peer slots may follow the setup fields.
	next := len(e.types) + 2
	for id := range e.types {
		if m := e.tables[id]; m != nil {
			m.mask = 1 << id
			m.base = next
			m.keys = m.keys[:min(len(m.keys), max(0, 64-next))]
			for range m.keys {
				m.mask |= 1 << next
				next++
			}
		}
	}
}

// A sorted insertion can move every entry. The journal saves the map
// as one part even when the dependency analysis separates its keys.
func (e *emitter) journalAccess() string {
	if len(e.tables) == 0 {
		return pattern("@accessSSA")
	}
	e.line("func @journalSSA(s *@worldSSA,id int)@st.Access{a:=@accessSSA(s,id)")
	for id := range e.types {
		if m := e.tables[id]; m != nil && len(m.keys) > 0 {
			e.line("if a.Read & %d!=0{a.Read=a.Read &^ %d | %d}", m.mask, m.mask, uint64(1)<<id)
			e.line("if a.Write & %d!=0{a.Write=a.Write &^ %d | %d}", m.mask, m.mask, uint64(1)<<id)
		}
	}
	e.line("return a}")
	return pattern("@journalSSA")
}

func mapBuiltin(c *ssa.Call) bool {
	switch builtin(c) {
	case "delete", "len", "clear":
		_, ok := c.Call.Args[0].Type().Underlying().(*types.Map)
		return ok
	}
	return false
}

// A missing key yields a nil pointer. Only accept uses where we can
// preserve that value or check the dereference before touching storage.
// Entries point into setup arrays, which never move during collection.
func (m *table) checkPointers(b *body, ins ssa.Instruction) {
	switch x := ins.(type) {
	case *ssa.Call:
		// planTables already proved len, clear or delete.
		return
	case *ssa.Lookup:
		if b.end == 0 || x.CommaOk || x.Parent() != b.fn {
			fail(b.fn, x, "need a direct actor pointer lookup")
		}
		for _, use := range *x.Referrers() {
			switch u := use.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.Store:
				if u.Addr == x {
					continue
				}
			case *ssa.UnOp:
				if u.Op == token.MUL {
					continue
				}
			case *ssa.BinOp:
				if u.Op == token.EQL || u.Op == token.NEQ {
					continue
				}
			}
			fail(b.fn, use, "escaping map pointer")
		}
	default:
		fail(b.fn, ins, "need pointer entries initialized during setup")
	}
}

package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Every alias refers to the same table. Only its contents can change.
// A private table lives in an ordinary register and spills like an array.
type table struct {
	name      string
	key, elem types.Type
	capacity  int
	keys      []constant.Value
	dynamic   bool
	iter      bool
	storage   *cell
	local     ssa.Value
	inputs    []*table
	updates   []*ssa.MapUpdate
	parameter *ssa.Parameter
	pointers  bool
}

func (c *compiler) newTable(x ssa.Value) *table {
	typ := x.Type().Underlying().(*types.Map)
	t := &table{name: fmt.Sprintf("%sMap%d", c.world, len(c.maps)), key: typ.Key().Underlying(), elem: typ.Elem().Underlying()}
	if _, ptr := typ.Elem().Underlying().(*types.Pointer); ptr {
		t.pointers = true
		t.elem = types.Typ[types.Int]
	}
	v := &cell{typ: x.Type(), table: t, label: "map"}
	t.storage = v
	c.maps = append(c.maps, t)
	c.cells[x] = v
	return t
}

func (c *compiler) makeTable(x *ssa.MakeMap, local bool) error {
	typ := x.Type().Underlying().(*types.Map)
	ptr, pointer := typ.Elem().Underlying().(*types.Pointer)
	if !scalar(typ.Key()) || !scalar(typ.Elem()) && (local || !pointer || !scalar(ptr.Elem())) {
		return at(x.Parent(), x.Pos(), "need scalar map keys and values")
	}
	t := c.newTable(x)
	v := t.storage
	if local && c.actors[x.Parent()] && singleVisit(x.Block()) && passedMap(x) {
		// A helper borrows this map by address. It must see the same table
		// as its caller, even after either frame pauses.
		v.local = true
		v.field = fmt.Sprintf("local%d", len(c.locals))
		c.locals = append(c.locals, v)
	} else if local {
		t.local = x
		c.variable(x)
	} else {
		v.field = fmt.Sprintf("X%d", len(c.shared))
		c.shared = append(c.shared, v)
	}
	return nil
}

func passedMap(a *ssa.MakeMap) bool {
	for _, use := range *a.Referrers() {
		if call, ok := use.(*ssa.Call); ok && call.Call.StaticCallee() != nil {
			return true
		}
	}
	return false
}

func readOnlyMap(p *ssa.Parameter) bool {
	for _, ins := range *p.Referrers() {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Range, *ssa.Lookup:
		case *ssa.Call:
			if !lengthOf(x) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Copying a register is valid only for a read-only parameter.
func (c *compiler) mapArgument(p *ssa.Parameter, m *table) bool {
	if _, ok := m.local.(*ssa.MakeMap); !ok || !readOnlyMap(p) {
		return false
	}
	if c.cells[p] == nil {
		c.newTable(p).local = p
		c.variable(p)
	}
	dst := c.mapAt(p)
	if dst == nil || dst.local != p {
		return false
	}
	dst.inputs = append(dst.inputs, m)
	return true
}

// A helper called on several addressable maps reads the one selected
// by its caller. The saved return PC already records that choice.
func (c *compiler) bindMaps(p *ssa.Parameter, old, next *table) bool {
	if old == nil || next == nil || old.local != nil || next.local != nil || next.parameter != nil || !readOnlyMap(p) {
		return false
	}
	if _, scanned := c.blocks[p.Parent().Blocks[0]]; scanned {
		return false
	}
	if old.parameter == nil {
		m := c.newTable(p)
		m.parameter = p
		m.inputs = []*table{old}
		old = m
	}
	if old.parameter != p {
		return false
	}
	old.inputs = append(old.inputs, next)
	return true
}

func (c *compiler) selectMap(m *table) error {
	p := m.parameter
	fn := p.Parent()
	index := slices.Index(fn.Params, p)
	var selection strings.Builder
	fmt.Fprintf(&selection, "(*([...]*%s{", m.name)
	for _, call := range c.calls[fn] {
		src := c.mapAt(c.arguments(call)[index])
		if !c.actors[call.Parent()] || src == nil || src.parameter != nil || src.local != nil {
			return at(call.Parent(), call.Pos(), "need an addressable map from an actor")
		}
		fmt.Fprintf(&selection, "%d:(*%s)(&%s),", c.pc[call], m.name, src.storage.reference())
	}
	selection.WriteString("}[s.callers[0]]))")
	m.storage.selection = selection.String()
	return nil
}

// Later stores can increase a caller's capacity. Compare the finished
// layouts before converting between named tables at a call.
func (c *compiler) mapParameters() error {
	// Count helper invocations only after discovery includes all callers.
	for _, m := range c.maps {
		for _, x := range m.updates {
			n := 1
			if _, constant := x.Key.(*ssa.Const); !constant {
				n = c.mapVisits(x.Block(), m.local == nil && !m.storage.local, map[*ssa.Function]bool{})
				if n == 0 {
					return at(x.Parent(), x.Pos(), "need a bounded map insertion")
				}
			}
			if err := m.reserve(x, n); err != nil {
				return err
			}
		}
	}
	for _, m := range c.maps {
		if m.parameter != nil {
			if err := c.selectMap(m); err != nil {
				return err
			}
		}
	}
	// Map conversions require identical underlying table types. A
	// table can be an argument of more than one such helper.
	for changed := true; changed; {
		changed = false
		for _, m := range c.maps {
			for _, src := range m.inputs {
				src.keys = nil
				if src.capacity != m.capacity {
					m.capacity = max(m.capacity, src.capacity)
					src.capacity = m.capacity
					changed = true
				}
			}
		}
	}
	return nil
}

func (m *table) reserve(x *ssa.MapUpdate, n int) error {
	if n > 1024-m.capacity {
		return at(x.Parent(), x.Pos(), "map exceeds snapshot budget")
	}
	m.capacity += n
	if m.local == nil && !m.dynamic {
		k, ok := x.Key.(*ssa.Const)
		if !ok || len(m.keys) >= 64 {
			m.dynamic = true
			m.keys = nil
		} else if m.slot(k) < 0 {
			m.keys = append(m.keys, normalized(k).Value)
		}
	}
	return nil
}

func (c *compiler) mapAt(x ssa.Value) *table {
	if v := c.cells[x]; v != nil {
		return v.table
	}
	return nil
}

func (s *initializer) mapUpdate(x *ssa.MapUpdate) error {
	m := s.mapAt(x.Map)
	key, val := s.operand(x.Key), s.operand(x.Value)
	if m != nil && m.pointers {
		// Zero is the missing key. Keep the saved address independent
		// of the entry so a delete cannot invalidate an earlier lookup.
		v := s.address(x.Value)
		if v == nil || !scalar(v.typ) || v.register != nil || v.indexValue != nil || v.local || v.backing != nil && len(v.backing.members) > 64 {
			return at(x.Parent(), x.Pos(), "need a fixed scalar map value address")
		}
		val = fmt.Sprint(s.refs.number(v) + 1)
	}
	if m == nil || key == "" || val == "" {
		return at(x.Parent(), x.Pos(), "need a known initial map entry")
	}
	if err := m.reserve(x, 1); err != nil {
		return err
	}
	s.initCode = append(s.initCode, fmt.Sprintf("%s.put(%s,%s)", m.storage.reference(), key, val))
	return nil
}

// A computed key can add a new entry every time the store executes.
// Multiply nested loop trips and add distinct call sites. Each actor has
// its own local map, but all actors can grow a captured map.
func (c *compiler) mapVisits(b *ssa.BasicBlock, shared bool, active map[*ssa.Function]bool) int {
	fn := b.Parent()
	if active[fn] {
		return 0
	}
	active[fn] = true
	defer delete(active, fn)
	n := 0
	if c.actors[fn] {
		for _, e := range c.entries {
			if e.fn == fn {
				n++
				if !shared {
					break
				}
			}
		}
	} else {
		for _, call := range c.calls[fn] {
			visits := c.mapVisits(call.Block(), shared, active)
			if visits == 0 || visits > 1024-n {
				return 0
			}
			n += visits
		}
	}
	if n == 0 || n > 1024 {
		return 0
	}
	backEdges(fn, func(tail, head *ssa.BasicBlock) {
		if n == 0 {
			return
		}
		trips, ok := mapLoopTrips(tail, head, b)
		if !ok || trips < 1 || trips > 1024/n {
			n = 0
			return
		}
		n *= trips
	})
	return n
}

func (c *compiler) mapOperation(ins ssa.Instruction) (bool, error) {
	var m *table
	switch x := ins.(type) {
	case *ssa.MakeMap:
		if c.observers[x.Parent()] {
			return false, nil
		}
		return true, c.makeTable(x, true)
	case *ssa.Lookup:
		m = c.mapAt(x.X)
		if m != nil && m.pointers {
			if x.CommaOk || c.observers[x.Parent()] || !c.bindReference(x) {
				return true, at(x.Parent(), x.Pos(), "need a direct map pointer lookup")
			}
		} else if m != nil && !x.CommaOk {
			c.variable(x)
		}
	case *ssa.MapUpdate:
		if m = c.mapAt(x.Map); m != nil {
			if c.observers[x.Parent()] {
				return false, nil
			}
			if m.pointers {
				return true, at(x.Parent(), x.Pos(), "need fixed pointer map entries")
			}
			m.updates = append(m.updates, x)
		}
	case *ssa.Range:
		if m = c.mapAt(x.X); m != nil {
			if m.pointers {
				return true, at(x.Parent(), x.Pos(), "need scalar map range values")
			}
			c.variable(x)
			m.iter = true
		}
	case *ssa.Next:
		if it, ok := x.Iter.(*ssa.Range); ok && !x.IsString {
			m = c.mapOps[it]
		}
	case *ssa.Call:
		b, ok := x.Call.Value.(*ssa.Builtin)
		if !ok || len(x.Call.Args) == 0 {
			return false, nil
		}
		m = c.mapAt(x.Call.Args[0])
		if m == nil {
			return false, nil
		}
		switch b.Object() {
		case types.Universe.Lookup("len"):
			c.variable(x)
		case types.Universe.Lookup("clear"), types.Universe.Lookup("delete"):
			if c.observers[x.Parent()] {
				return true, at(x.Parent(), x.Pos(), "map mutation in check")
			}
		default:
			return false, nil
		}
	}
	if m == nil {
		return false, nil
	}
	if c.mapOps == nil {
		c.mapOps = map[ssa.Instruction]*table{}
	}
	c.mapOps[ins] = m
	return true, nil
}

// Constant insertions let us reserve one stable slot per key. A write
// then changes just that journal part, regardless of insertion order.
// A range needs the sorted cursor supplied by the general table.
func (m *table) slots() bool { return !m.iter && len(m.keys) > 1 }

func (m *table) slot(key ssa.Value) int {
	k, ok := key.(*ssa.Const)
	if ok {
		for i, v := range m.keys {
			if constant.Compare(v, token.EQL, normalized(k).Value) {
				return i
			}
		}
	}
	return -1
}

func (m *table) emitSlots(c *compiler) {
	t := m.name
	c.line("type %sEntry struct{v %s;ok bool}", t, m.elem)
	c.line("type %s [%d]%sEntry", t, len(m.keys), t)
	c.line("func(m *%s)find(k %s)*%sEntry{switch k{", t, m.key, t)
	for i, k := range m.keys {
		c.line("case %s:return &m[%d]", k.ExactString(), i)
	}
	c.line("};return nil}")
	c.line("func(m *%s)get(k %s)(v %s,ok bool){if p:=m.find(k);p!=nil{return p.v,p.ok};return}", t, m.key, m.elem)
	c.line("func(m *%s)put(k %s,v %s){*m.find(k)=%sEntry{v,true}}", t, m.key, m.elem, t)
	c.line("func(m *%s)remove(k %s){if p:=m.find(k);p!=nil{*p=%sEntry{}}}", t, m.key, t)
	c.line("func(m *%s)size()(n int){for i:=range m{if m[i].ok{n++}};return}", t)
}

func (m *table) emit(c *compiler) {
	if m.slots() {
		m.emitSlots(c)
		return
	}
	cursor := ""
	if m.iter {
		cursor = m.name + "Iter"
	}
	emitTable(c.line, m.name, cursor, m.key.String(), m.elem.String(), m.key.(*types.Basic).Info()&types.IsBoolean != 0, m.capacity)
}

// Mirror the generated types so layout and spills use their actual size.
func (m *table) typ(cursor bool) types.Type {
	name := m.name
	if m.slots() {
		entry := types.NewStruct([]*types.Var{types.NewField(token.NoPos, nil, "v", m.elem, false), types.NewField(token.NoPos, nil, "ok", types.Typ[types.Bool], false)}, nil)
		return types.NewNamed(types.NewTypeName(token.NoPos, nil, name, nil), types.NewArray(entry, int64(len(m.keys))), nil)
	}
	keys := types.NewArray(m.key, int64(m.capacity))
	fields := []types.Type{types.Typ[types.Int], keys, types.NewArray(m.elem, int64(m.capacity))}
	if cursor {
		name += "Iter"
		fields = []types.Type{keys, types.Typ[types.Int], types.Typ[types.Int]}
	}
	var vars []*types.Var
	for i, t := range fields {
		vars = append(vars, types.NewField(token.NoPos, nil, fmt.Sprintf("F%d", i), t, false))
	}
	return types.NewNamed(types.NewTypeName(token.NoPos, nil, name, nil), types.NewStruct(vars, nil), nil)
}

// The SSA extracts need not be consecutive. Assign all projections
// where the tuple is produced, before a later instruction can suspend.
func (c *compiler) tuple(v ssa.Value, count int, expr string) {
	names := make([]string, count)
	for i := range names {
		names[i] = fmt.Sprintf("result%d", i)
	}
	c.line("{%s:=%s", strings.Join(names, ","), expr)
	for _, n := range names {
		c.line("_=%s", n)
	}
	for _, result := range results(v) {
		c.line("%s=%s", c.vars[result], names[resultIndex(result)])
	}
	c.line("}")
}

func (c *compiler) emitMap(m *table, ins ssa.Instruction) {
	dst := m.storage.reference()
	if m.local != nil {
		dst = c.vars[m.local]
	}
	if c.memory && len(c.gaps) > 0 && !c.observers[ins.Parent()] {
		c.line("acted=true")
	}
	switch x := ins.(type) {
	case *ssa.Lookup:
		c.tuple(x, 2, fmt.Sprintf("%s.get(%s)", dst, c.expr(x.Index)))
	case *ssa.MapUpdate:
		c.line("%s.put(%s,%s)", dst, c.expr(x.Key), c.expr(x.Value))
	case *ssa.Range:
		c.line("%s=%sIter{keys:%s.keys,n:%s.n}", c.vars[x], m.name, dst, dst)
	case *ssa.Next:
		c.tuple(x, 3, fmt.Sprintf("%s.next(&%s)", dst, c.vars[x.Iter]))
	case *ssa.Call:
		switch x.Call.Value.(*ssa.Builtin).Object() {
		case types.Universe.Lookup("delete"):
			c.line("%s.remove(%s)", dst, c.expr(x.Call.Args[1]))
		case types.Universe.Lookup("clear"):
			c.line("%s=%s{}", dst, m.name)
		case types.Universe.Lookup("len"):
			if m.slots() {
				c.line("%s=%s.size()", c.vars[x], dst)
			} else {
				c.line("%s=%s.n", c.vars[x], dst)
			}
		}
	}
}

const tableBudget = 1024

// A head test runs once more than the body. Omit that extra slot only
// when the header cannot insert a key, even through a call.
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

// mapLoopTrips bounds the visits to block due to the loop closed by
// tail -> head. An unrelated loop contributes a factor of one.
func mapLoopTrips(tail, head, block *ssa.BasicBlock) (int, bool) {
	edge := backEdge{tail: tail, head: head}
	if !edge.contains(block) {
		return 1, true
	}
	return edge.mapTrips()
}

// emitTable writes a sorted, comparable map and an optional iterator.
// The caller bounds the number of distinct keys across every schedule.
func emitTable(line func(string, ...any), t, cursor, k, v string, boolean bool, capacity int) {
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

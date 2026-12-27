package ssac

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// One contiguous range of workers. Each column has one scalar per
// worker. Other actors and checks may observe shared scalars only.
type laneGroup struct {
	at       *ssa.Call
	first, n int
	inferred bool
	columns  []int
	slots    []types.Type
	initial  []initialValue
	workers  *body
}

func (s *setup) declareLanes(x *ssa.Call) bool {
	fn, ok := x.Call.Value.(*ssa.Function)
	if !ok || len(x.Call.Args) != 3 || x.Call.Args[0] != s.root.Params[0] {
		return false
	}
	pkg := s.root.Prog.ImportedPackage("github.com/loov/schedtest")
	if pkg == nil || fn.Object() == nil {
		return false
	}
	scope := pkg.Pkg.Scope()
	infer := fn.Object() == scope.Lookup("InferLanes")
	if !infer && fn.Object() != scope.Lookup("Lanes") {
		return false
	}
	first, ok := staticIndex(x.Call.Args[1])
	if !ok {
		fail(s.root, x, "need constant first lane")
	}
	var n int
	var r setupView
	if infer {
		n, ok = staticIndex(x.Call.Args[2])
	} else {
		r, ok = s.views.values[x.Call.Args[2]]
		n = r.high - r.low
	}
	if !ok || n < 2 || n > 64 || first > len(s.labels)-n {
		fail(s.root, x, "need 2..64 registered lanes")
	}
	l := s.lanes
	if l == nil {
		l = &laneGroup{at: x, first: first, n: n, inferred: infer}
		s.lanes = l
	} else if infer || l.inferred || l.first != first || l.n != n {
		fail(s.root, x, "incompatible lane ranges")
	}
	if !infer {
		s.column(x, r)
	}
	return true
}

func (s *setup) column(at *ssa.Call, r setupView) {
	l := s.lanes
	a, ok := s.types[r.field].(*types.Array)
	if !ok || !scalar(a.Elem()) || r.array || r.element || r.low != 0 || r.high != l.n || r.limit != l.n || a.Len() != int64(l.n) || slices.Contains(l.columns, r.field) {
		fail(s.root, at, "need disjoint full scalar lane slices")
	}
	l.columns = append(l.columns, r.field)
}

// Groups are still separate at this point because every closure
// captures its own loop variable. Prove that this is the only varying
// binding before replacing those variables by the local actor number.
func (s *setup) planLanes() {
	l := s.lanes
	if l == nil {
		if len(s.named) > 0 {
			fail(s.root, s.named[0], "named int outside lanes")
		}
		return
	}
	bad := func(reason string) { fail(s.root, l.at, reason) }
	start := slices.IndexFunc(s.groups, func(b *body) bool { return b.first == l.first })
	if start < 0 {
		bad("lane range splits a registration")
	}
	b := s.groups[start]
	l.workers = b
	var index *ssa.FreeVar
	ids := map[int]bool{}
	end := start + 1
	if b.end == l.first+1 {
		end = start + l.n
		if end > len(s.groups) {
			bad("missing worker registrations")
		}
		for _, other := range s.groups[start:end] {
			if other.end != other.first+1 || b.fn != other.fn || !maps.Equal(b.views, other.views) || len(other.records) != 0 {
				bad("need identical lane closures")
			}
		}
		for _, v := range b.fn.FreeVars {
			if _, slot := b.captures[v]; !slot {
				continue
			}
			if b.captures[v] == s.groups[start+1].captures[v] {
				for _, other := range s.groups[start:end] {
					if other.captures[v] != b.captures[v] {
						bad("varying shared lane capture")
					}
				}
				continue
			}
			if index != nil {
				bad("ambiguous lane captures")
			}
			index = v
			for i, other := range s.groups[start:end] {
				id, ok := other.captures[v]
				if !ok || !types.Identical(s.types[id].Underlying(), types.Typ[types.Int]) {
					bad("need int lane index")
				}
				n, ok := staticIndex(s.initial(scalarCell{field: id}, s.types[id]))
				if !ok || n != i {
					bad("need consecutive zero-based lane indices")
				}
				ids[id] = true
			}
		}
		if index == nil {
			bad("missing lane index")
		}
		delete(b.captures, index)
		b.end = l.first + l.n
		s.groups = slices.Delete(s.groups, start+1, end)
	} else if b.end != l.first+l.n || l.first != 0 || l.inferred {
		bad("need one complete zero-based actor group")
	}
	if len(s.channels) > 0 || s.edges || len(s.initialEdges) > 0 {
		bad("unsupported lane storage")
	}
	for _, alloc := range s.named {
		if !ids[s.fields[alloc]] {
			fail(s.root, alloc, "named int outside lane index")
		}
	}
	for _, other := range slices.Concat(s.groups, s.checks) {
		if len(other.records) != 0 || other != b && len(other.views) != 0 {
			bad("lane storage visible outside workers")
		}
		for _, id := range other.captures {
			if ids[id] || !(scalar(s.types[id]) || s.mutexes[id]) {
				bad("unsupported shared lane capture")
			}
		}
	}
	for _, v := range b.fn.FreeVars {
		r := b.views[v]
		if r == nil {
			continue
		}
		if l.inferred {
			s.column(l.at, r.setupView)
		}
		if !slices.Contains(l.columns, r.field) || r.low != 0 || r.high != l.n || r.array || r.element {
			bad("undeclared lane view")
		}
	}
	if len(l.columns) == 0 || len(l.columns) != len(b.views) {
		bad("need one captured slice per lane column")
	}
	b.bindLanes(index, l)
	s.packLanes(ids)
}

// No other use may expose the actor number, access another lane,
// retain an element pointer, or rebind a column. Resolve the validated
// addresses directly on resume, even when the RHS parks at Choose.
func (b *body) bindLanes(index *ssa.FreeVar, l *laneGroup) {
	b.own = map[ssa.Value]int{}
	indices := map[ssa.Value]bool{}
	columns := map[ssa.Value]int{}
	used := map[int]bool{}
	for _, block := range b.fn.Blocks {
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.UnOp:
				if x.Op == token.MUL {
					if index != nil && x.X == index {
						indices[x] = true
						b.omit[x] = true
						continue
					}
					if r := b.views[x.X]; r != nil {
						columns[x] = r.field
						b.omit[x] = true
						continue
					}
				}
			case *ssa.Call:
				if index == nil && method(x, b.fn.Params[0], "Index") {
					indices[x] = true
					b.omit[x] = true
				}
			}
		}
	}
	for _, block := range b.fn.Blocks {
		for _, ins := range block.Instrs {
			if x, ok := ins.(*ssa.IndexAddr); ok {
				id, col := columns[x.X]
				if !col || !indices[x.Index] {
					fail(b.fn, x, "need direct own-lane index")
				}
				b.own[x] = id
				used[id] = true
				b.omit[x] = true
			}
		}
	}
	for _, block := range b.fn.Blocks {
		for _, ins := range block.Instrs {
			if b.omit[ins] {
				continue
			}
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			for _, arg := range ins.Operands(nil) {
				v := *arg
				if _, col := columns[v]; col || b.views[v] != nil || indices[v] || index != nil && v == index {
					fail(b.fn, ins, "escaping lane index or slice")
				}
				if v == b.fn.Params[0] {
					c, ok := ins.(*ssa.Call)
					if !ok || !(method(c, v, "Step") || method(c, v, "Choose")) {
						fail(b.fn, ins, "escaping lane actor")
					}
				}
				if _, addr := b.own[v]; addr {
					switch x := ins.(type) {
					case *ssa.UnOp:
						if x.Op == token.MUL {
							continue
						}
					case *ssa.Store:
						if x.Addr == v && scalar(x.Val.Type()) {
							continue
						}
					}
					fail(b.fn, ins, "escaping lane element address")
				}
			}
		}
	}
	if len(used) != len(l.columns) {
		fail(b.fn, l.at, "unused or aliased lane column")
	}
}

// Each slot is private to one worker. Keep it alongside the frame
// so compact rollback saves the two as one part. The index cells are
// constants and the old array fields have no remaining users.
func (s *setup) packLanes(indices map[int]bool) {
	l := s.lanes
	cols := map[int]int{}
	for i, id := range l.columns {
		cols[id] = i
		l.slots = append(l.slots, s.types[id].(*types.Array).Elem())
	}
	b := l.workers
	b.views = nil
	for v, id := range b.own {
		b.own[v] = cols[id]
	}
	next := make([]int, len(s.types))
	var shared []types.Type
	locks := map[int]bool{}
	for id, t := range s.types {
		if _, col := cols[id]; col || indices[id] {
			continue
		}
		next[id] = len(shared)
		if s.mutexes[id] {
			locks[next[id]] = true
		}
		shared = append(shared, t)
	}
	s.types, s.mutexes = shared, locks
	for _, b := range slices.Concat(s.groups, s.checks) {
		for v, id := range b.captures {
			b.captures[v] = next[id]
		}
	}
	inits := s.initialValues
	s.initialValues = nil
	clear(s.initialIndex)
	for _, init := range inits {
		if slot, ok := cols[init.dst.field]; ok {
			init.dst.field = slot
			l.initial = append(l.initial, init)
		} else if !indices[init.dst.field] {
			init.dst.field = next[init.dst.field]
			s.initialize(init.dst, init.value)
		}
	}
}

// Compare the entire frame and all private elements in a fixed order.
// Equal rows are also the choices that Representative can skip.
func (e *emitter) laneCode() {
	l := e.lanes
	b := l.workers
	if len(b.layout.private) != 0 || len(e.sites) != 0 {
		fail(e.root, l.at, "private allocations in lanes")
	}
	// Reset only the continuation on a pause or return. The slot
	// survives until the actor explicitly overwrites it.
	e.line("type laneSSA struct{frame%sSSA", b.suffix)
	for i, t := range l.slots {
		e.line("Slot%d %s", i, t)
	}
	e.line("}")
	e.line("func lessSSA(s *worldSSA,i,j int)bool{")
	compare := func(left, right string, t types.Type) {
		if !scalar(t) {
			fail(e.root, l.at, "non-scalar saved lane register")
		}
		if t.(*types.Basic).Info()&types.IsBoolean != 0 {
			e.line("if %s!=%s{return !%s}", left, right, left)
		} else {
			e.line("if %s!=%s{return %s<%s}", left, right, left, right)
		}
	}
	e.line("a,b:=s.Actors%s[i],s.Actors%s[j]", b.suffix, b.suffix)
	compare("a.PC", "b.PC", types.Typ[types.Int])
	for _, v := range b.saved {
		compare("a."+b.names[v], "b."+b.names[v], v.Type())
	}
	for i, t := range l.slots {
		compare(fmt.Sprintf("a.Slot%d", i), fmt.Sprintf("b.Slot%d", i), t)
	}
	e.line("return false}")
	e.line("func canonicalSSA(s worldSSA)worldSSA{")
	if e.panics {
		e.line(`if s.Panic.Fault!=""{return s}`)
	}
	e.line("for k:=1;k<%d;k++{for i:=k;i>0;i--{j:=i-1;if !lessSSA(&s,i,j){break}", l.n)
	e.line("a:=&s.Actors%s;a[i],a[j]=a[j],a[i]", b.suffix)
	e.line("}};return s}")
	e.line("func representativeSSA(s *worldSSA,id int)bool{i:=id-%d;if i<0||i>=%d{return true}", l.first, l.n)
	e.line("for j:=0;j<i;j++{if s.Actors%s[i]==s.Actors%s[j]{return false}};return true}", b.suffix, b.suffix)
}

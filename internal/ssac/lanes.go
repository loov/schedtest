package ssac

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// A record array keeps its original slice bounds during setup. Each
// element uses the ordinary setup record layout for field accesses,
// nested literals and copies. Only a declared column can use this
// representation, since it disappears before emitting world fields.
type laneArray struct {
	at   *ssa.Alloc
	rows []*record
}

func (s *setup) laneArray(at *ssa.Alloc, a *types.Array) bool {
	if _, ok := a.Elem().Underlying().(*types.Struct); !ok {
		return false
	}
	if a.Len() < 2 || a.Len() > 64 || isMutex(a.Elem()) {
		fail(s.root, at, "need 2..64 lane records")
	}
	if s.arrays == nil {
		s.arrays = map[int]*laneArray{}
	}
	id := len(s.types)
	s.fields[at] = id
	s.types = append(s.types, a)
	layout := &laneArray{at: at}
	s.arrays[id] = layout
	for range a.Len() {
		r := s.record(at, a.Elem())
		for _, t := range s.types[r.slot:r.end] {
			if !scalar(t) && !isMutex(t) {
				fail(s.root, at, "need scalar or mutex lane fields")
			}
		}
		layout.rows = append(layout.rows, r)
	}
	return true
}

// One contiguous range of workers. Each column contributes one or
// more private scalar slots to each worker's row.
type laneGroup struct {
	at         *ssa.Call
	first, n   int
	inferred   bool
	observed   bool
	pins       bool
	conditions []int
	columns    []int
	slots      []types.Type
	initial    []initialValue
	workers    *body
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
	if !ok || !scalar(a.Elem()) && s.arrays[r.field] == nil || r.array || r.element || r.low != 0 || r.high != l.n || r.limit != l.n || a.Len() != int64(l.n) || slices.Contains(l.columns, r.field) {
		fail(s.root, at, "need disjoint full lane slices")
	}
	l.columns = append(l.columns, r.field)
}

// Groups are still separate at this point because every closure
// captures its own loop variable. Prove that this is the only varying
// binding before replacing those variables by the local actor number.
func (s *setup) planLanes() {
	l := s.lanes
	if l == nil {
		for _, a := range s.arrays {
			fail(s.root, a.at, "record array needs a lane declaration")
		}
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
			if other.end != other.first+1 || b.fn != other.fn || !maps.Equal(b.views, other.views) ||
				!maps.Equal(b.bound, other.bound) || len(other.records) != 0 {
				bad("need identical lane closures")
			}
		}
		for _, v := range b.fn.FreeVars {
			if _, slot := b.captures[v]; !slot {
				continue
			}
			if b.captures[v] == s.groups[start+1].captures[v] {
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
		// Folding a captured pointer can key a binding by its load
		// instead of the free variable. Compare all remaining keys.
		for _, other := range s.groups[start:end] {
			delete(other.captures, index)
			if !maps.Equal(b.captures, other.captures) {
				bad("varying shared lane capture")
			}
		}
		b.end = l.first + l.n
		s.groups = slices.Delete(s.groups, start+1, end)
	} else if b.end != l.first+l.n || l.first != 0 || l.inferred {
		bad("need one complete zero-based actor group")
	}
	if s.edges || len(s.initialEdges) > 0 {
		bad("unsupported lane storage")
	}
	for _, alloc := range s.named {
		if !ids[s.fields[alloc]] {
			fail(s.root, alloc, "named int outside lane index")
		}
	}
	for _, other := range slices.Concat(s.groups, s.checks) {
		if len(other.records) != 0 || other.end == 0 && len(other.views) != 0 {
			bad("lane storage visible outside workers")
		}
		for _, id := range other.captures {
			if ids[id] || !(scalar(s.types[id]) || s.mutexes[id] || s.channels[id] != nil) {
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
	for id, a := range s.arrays {
		if !slices.Contains(l.columns, id) {
			fail(s.root, a.at, "record array outside lanes")
		}
	}
	s.bindLanes(index)
	s.packLanes(ids)
}

// No other use may expose the actor number, retain an element pointer,
// or rebind a column. Resolve the validated addresses directly on
// resume, even when the RHS parks at Choose.
func (s *setup) bindLanes(index *ssa.FreeVar) {
	l, b := s.lanes, s.lanes.workers
	b.laneMutex = map[ssa.Instruction]bool{}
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
	// Every worker has the same field paths. Use the first row as
	// a template and translate its field numbers in packLanes.
	paths := records{}
	// A private option table has no lane addresses.
	options := b.choiceLiterals(b.fn.Blocks)
	for _, block := range b.fn.DomPreorder() {
		for _, ins := range block.Instrs {
			if options[ins] {
				continue
			}
			switch x := ins.(type) {
			case *ssa.IndexAddr:
				id, col := columns[x.X]
				if col && s.arrays[id] == nil && l.peerIndex(x, indices, func(op *ssa.BinOp) { b.omit[op] = true }) {
					l.bindPeer(x, id)
					used[id] = true
					b.omit[x] = true
					continue
				}
				if !col || !indices[x.Index] {
					fail(b.fn, x, "need direct own-lane index")
				}
				if a := s.arrays[id]; a != nil {
					paths[x] = a.rows[0]
				} else {
					b.own[x] = id
				}
				used[id] = true
				b.omit[x] = true
			case *ssa.FieldAddr:
				if paths.bind(x, b.own) {
					b.omit[x] = true
				}
			}
		}
	}
	var loads []*ssa.UnOp
	for _, block := range b.fn.Blocks {
		held := map[int]*ssa.Call{}
		for _, ins := range block.Instrs {
			if b.omit[ins] {
				continue
			}
			if _, debug := ins.(*ssa.DebugRef); debug {
				continue
			}
			if call, ok := ins.(*ssa.Call); ok && s.laneCallback(call, indices, columns, used) {
				continue
			}
			if x, ok := ins.(*ssa.UnOp); ok && x.Op == token.MUL && paths[x.X] != nil {
				loads = append(loads, x)
				continue
			}
			for _, arg := range ins.Operands(nil) {
				v := *arg
				if _, col := columns[v]; col || paths[v] != nil || b.views[v] != nil || indices[v] || index != nil && v == index {
					fail(b.fn, ins, "escaping lane index or slice")
				}
				if v == b.fn.Params[0] {
					c, ok := ins.(*ssa.Call)
					if !ok || !(method(c, v, "Step") || method(c, v, "Choose") || method(c, v, "ChooseNamed")) {
						fail(b.fn, ins, "escaping lane actor")
					}
				}
				id, own := b.own[v]
				_, peer := b.observer.peer[v]
				if own || peer {
					if own && s.mutexes[id] {
						b.bindPrivateMutex(held, ins, v, id)
						continue
					}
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
		for _, call := range held {
			fail(b.fn, call, "private lock needs an unlock in the same block")
		}
	}
	b.comparisons = map[ssa.Instruction]*laneComparison{}
	for _, load := range loads {
		b.compareLane(load, paths[load.X])
	}
	if len(used) != len(l.columns) {
		fail(b.fn, l.at, "unused or aliased lane column")
	}
}

// A private lock always pauses, but only its own worker can observe
// it. Require balanced direct calls in each basic block. The PC then
// determines which locks are held, even when a step separates the
// calls or the block repeats. No lock bit or shared access is needed.
func (b *body) bindPrivateMutex(held map[int]*ssa.Call, ins ssa.Instruction, v ssa.Value, id int) {
	call, ok := ins.(*ssa.Call)
	switch {
	case ok && method(call, v, "Lock"):
		if held[id] != nil {
			fail(b.fn, ins, "private mutex already locked")
		}
		held[id] = call
	case ok && method(call, v, "Unlock"):
		if held[id] == nil {
			fail(b.fn, ins, "unmatched private unlock")
		}
		delete(held, id)
		b.omit[ins] = true
	default:
		fail(b.fn, ins, "need a direct private mutex operation")
	}
	b.laneMutex[ins] = true
}

// Keep each worker's slots alongside its frame. Compact rollback can
// save the two as one part unless another worker writes the slots.
// Index cells are constants and the array fields have no remaining users.
func (s *setup) packLanes(removed map[int]bool) {
	l := s.lanes
	cols := map[int]lanePosition{}
	for _, id := range l.columns {
		base := len(l.slots)
		if a := s.arrays[id]; a != nil {
			removed[id] = true
			for i, r := range a.rows {
				slot := base
				for j := r.slot; j < r.end; j++ {
					if s.mutexes[j] {
						removed[j] = true
						continue
					}
					if i == 0 {
						l.slots = append(l.slots, s.types[j])
					}
					cols[j] = lanePosition{slot, i}
					slot++
				}
			}
		} else {
			cols[id] = lanePosition{base, -1}
			l.slots = append(l.slots, s.types[id].(*types.Array).Elem())
		}
	}
	b := l.workers
	for _, other := range s.groups {
		if other != b && len(other.views) > 0 {
			s.bindLaneObserver(other, cols)
		}
	}
	b.views = nil
	for _, cmp := range b.comparisons {
		cmp.base = cols[cmp.base].slot
	}
	for v, id := range b.own {
		if s.mutexes[id] {
			delete(b.own, v)
			continue
		}
		b.own[v] = cols[id].slot
	}
	for v, id := range b.observer.peer {
		b.observer.peer[v] = cols[id].slot
	}
	next := make([]int, len(s.types))
	var shared []types.Type
	locks := map[int]bool{}
	for id, t := range s.types {
		if _, col := cols[id]; col || removed[id] {
			continue
		}
		next[id] = len(shared)
		if s.mutexes[id] {
			locks[next[id]] = true
		}
		shared = append(shared, t)
	}
	s.types, s.mutexes = shared, locks
	channels := map[int]*channel{}
	for id, ch := range s.channels {
		ch.id = next[id]
		channels[ch.id] = ch
	}
	s.channels = channels
	for _, b := range slices.Concat(s.groups, s.checks) {
		for v, id := range b.captures {
			if _, private := cols[id]; private || removed[id] {
				fail(s.root, l.at, "lane field captured by address")
			}
			b.captures[v] = next[id]
		}
	}
	inits := s.initialValues
	s.initialValues = nil
	clear(s.initialIndex)
	for _, init := range inits {
		if pos, ok := cols[init.dst.field]; ok {
			init.dst.field = pos.slot
			if pos.row >= 0 {
				init.dst.low = pos.row
			}
			l.initial = append(l.initial, init)
		} else if !removed[init.dst.field] {
			init.dst.field = next[init.dst.field]
			s.initialize(init.dst, init.value)
		}
	}
}

// A single fixed group can have interchangeable frames without any
// private columns. Registration already proved that all actors have the
// same closure and bindings. Restrict inference to straight-line scalar
// updates and steps so no actor can observe its ID or leave other state
// behind when its frame moves. Other groups still compile as usual.
func (e *emitter) symmetryGroup() *laneGroup {
	if e.lanes != nil {
		return e.lanes
	}
	if len(e.groups) != 1 || e.groupSize != nil || e.sharedMemory || len(e.controls) != 0 || len(e.sites) != 0 {
		return nil
	}
	b := e.groups[0]
	if b.end < 2 || b.end > 64 || len(b.fn.Blocks) != 1 || len(b.layout.private) != 0 {
		return nil
	}
	for _, t := range e.types {
		if !scalar(t) {
			return nil
		}
	}
	for _, ins := range b.fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.UnOp:
			if _, ok := b.captures[x.X]; !ok || x.Op != token.MUL || !scalar(x.Type()) {
				return nil
			}
		case *ssa.Store:
			if _, ok := b.captures[x.Addr]; !ok || !scalar(x.Val.Type()) {
				return nil
			}
		case *ssa.BinOp:
			if x.Op != token.ADD && x.Op != token.SUB || !scalar(x.Type()) {
				return nil
			}
		case *ssa.Call:
			if !b.actorMethod(x, "Step") {
				return nil
			}
		default:
			return nil
		}
	}
	return &laneGroup{workers: b, n: b.end}
}

// A plain mutex stores no actor ID. A condition does, in its waiter
// bitmap. Carry that bit with the frame when sorting the group. Signal
// numbers the waiters in actor order, so only support broadcasts here.
//
// Require an unused actor argument even before expanding helpers. This
// excludes uses of Index through a call, alias or closure. Check the
// expanded instructions too, including deferred releases and loop bodies.
func (e *emitter) symmetryGroups() []*laneGroup {
	if l := e.symmetryGroup(); l != nil {
		return []*laneGroup{l}
	}
	if len(e.mutexes) == 0 || e.groupSize != nil || e.sharedMemory || e.clock || len(e.controls) != 0 || len(e.sites) != 0 || len(e.labels) > 64 {
		return nil
	}
	var conditions []int
	for i, t := range e.types {
		switch {
		case e.mutexes[i] && isMutex(t), scalar(t):
		case e.conditions[i] != nil && e.conditions[i].mode == plainLock:
			conditions = append(conditions, i)
		default:
			if a, ok := t.(*types.Array); !ok || !scalar(a.Elem()) {
				return nil
			}
		}
	}
	var groups []*laneGroup
	for _, b := range e.groups {
		if !b.lockGroup() {
			return nil
		}
		if n := b.end - b.first; n > 1 {
			groups = append(groups, &laneGroup{workers: b, first: b.first, n: n, conditions: conditions})
		}
	}
	return groups
}

func (b *body) lockGroup() bool {
	if len(b.fn.Params) != 1 || len(b.calls) != 0 || len(b.layout.private) != 0 || b.foreignRead || b.own != nil {
		return false
	}
	if refs := b.fn.Params[0].Referrers(); refs == nil || len(*refs) != 0 {
		return false
	}
	for _, v := range b.saved {
		if !scalar(v.Type()) {
			return false
		}
	}
	for _, ins := range b.code {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Phi, *ssa.If, *ssa.Jump, *ssa.Return, *ssa.Panic, *ssa.BinOp, *ssa.IndexAddr, *ssa.Store:
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
		case *ssa.Call, *ssa.Defer:
			if op := b.mutex[ins]; op != nil && op.mode == plainLock && !op.try {
				continue
			}
			op := b.cond[ins]
			if op == nil || op.mode != plainLock {
				return false
			}
			switch op.kind {
			case condWait, condEntry, condBroadcast:
			default:
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Compare the entire frame and all private elements in a fixed order.
// Equal rows are also the choices that Representative can skip.
func (e *emitter) laneOrder(l *laneGroup) {
	b := l.workers
	if len(b.layout.private) != 0 || len(e.sites) != 0 {
		fail(e.root, l.at, "private allocations in lanes")
	}
	e.line("func @less%dSSA(s *@worldSSA,i,j int)bool{", l.first)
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
	e.line("a,b:=s.%s,s.%s", b.frame("i"), b.frame("j"))
	compare("a.PC", "b.PC", types.Typ[types.Int])
	if b.varCount {
		compare("a.Choices", "b.Choices", types.Typ[types.Int])
	}
	for _, v := range b.saved {
		compare("a."+b.names[v], "b."+b.names[v], v.Type())
	}
	for i, t := range l.slots {
		compare(fmt.Sprintf("s.Actors%s[i].slots.Slot%d", b.suffix, i), fmt.Sprintf("s.Actors%s[j].slots.Slot%d", b.suffix, i), t)
	}
	// A peer can finish a transfer while the worker is asleep. The
	// pending operation belongs to the worker even though a handoff
	// journals the wait table separately from the actor frames.
	if len(b.comm) > 0 {
		e.line("x,y:=s.Wait[%d+i],s.Wait[%d+j]", l.first, l.first)
		compare("x.op", "y.op", types.Typ[types.Uint16])
		compare("x.index", "y.index", types.Typ[types.Uint16])
		compare("x.done", "y.done", types.Typ[types.Bool])
		compare("x.ok", "y.ok", types.Typ[types.Bool])
		e.line("for k,v:=range x.values{if w:=y.values[k];v!=w{return v<w}}")
	}
	for _, field := range l.conditions {
		compare(fmt.Sprintf("s.W%d[%d+i]", field, l.first), fmt.Sprintf("s.W%d[%d+j]", field, l.first), types.Typ[types.Bool])
	}
	e.line("return false}")
	pins := b.pinnedPeers()
	if len(pins) > 0 {
		l.pins = true
		e.line("func @pinnedSSA(s *@worldSSA)bool{for i:=range s.Actors%s {switch s.Actors%s[i].frame.PC{", b.suffix, b.suffix)
		for _, pc := range pins {
			e.line("case %d:return true", pc)
		}
		e.line("}};return false}")
	}
}

func (e *emitter) laneCode(groups []*laneGroup) {
	for _, l := range groups {
		b := l.workers
		// Reset only the continuation on a pause or return. The slot
		// survives until the actor explicitly overwrites it.
		if b.own != nil {
			e.line("type @laneSSA struct{frame @frame%sSSA; slots struct{", b.suffix)
			for i, t := range l.slots {
				e.line("Slot%d %s", i, t)
			}
			e.line("}}")
		}
		if l.observed && slices.ContainsFunc(e.groups, func(actor *body) bool { return !actor.sumsLanes(l.n) }) {
			e.line("func @canonicalSSA(s @worldSSA)@worldSSA{return s}")
			e.line("func @representativeSSA(*@worldSSA,int)bool{return true}")
			return
		}

		e.laneOrder(l)
	}
	e.line("func @canonicalSSA(s @worldSSA)@worldSSA{")
	if e.panics {
		e.line(`if s.Panic.Fault!=""{return s}`)
	}
	for _, l := range groups {
		b := l.workers
		e.line("for k:=1;k<%d;k++{for i:=k;i>0;i--{j:=i-1;if !@less%dSSA(&s,i,j){break}", l.n, l.first)
		e.line("a:=&s.Actors%s;a[i],a[j]=a[j],a[i]", b.suffix)
		if len(b.comm) > 0 {
			e.line("q:=s.Wait[%d:];q[i],q[j]=q[j],q[i]", l.first)
		}
		for _, field := range l.conditions {
			e.line("{q:=s.W%d[%d:];q[i],q[j]=q[j],q[i]}", field, l.first)
		}
		e.line("}}")
	}
	e.line("return s}")
	e.line("func @representativeSSA(s *@worldSSA,id int)bool{")
	for _, l := range groups {
		b := l.workers
		e.line("if i:=id-%d;i>=0&&i<%d{", l.first, l.n)
		if l.pins {
			e.line("if @pinnedSSA(s){return true}")
		}
		e.line("for j:=0;j<i;j++{")
		if len(b.comm) > 0 {
			e.line("if s.Wait[id]!=s.Wait[%d+j]{continue}", l.first)
		}
		for _, field := range l.conditions {
			e.line("if s.W%d[id]!=s.W%d[%d+j]{continue}", field, field, l.first)
		}
		e.line("if s.Actors%s[i]==s.Actors%s[j]{return false}}}", b.suffix, b.suffix)
	}
	e.line("return true}")
}

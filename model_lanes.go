package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/tools/go/ssa"
)

// lanes describes the actors, private slice elements and shared words in an
// indexed group.
type lanes struct {
	inferred string
	shared   []int64
	captures []int64
	first, n int
	id       types.Type
	idBase   int64
	columns  []object
	frames   map[[2]int64]laneFrame
	classes  map[string]ModelState
	laneRefs
}

// lanes associates a group of actors with their per-actor slices during setup.
func (v *Executor) lanes(args []ssa.Value) {
	if !v.setup {
		panic("Lanes belongs in scenario setup")
	}
	first := int(v.eval(args[1]))
	base, n, _, size := v.slice(args[2])
	v.declareColumn(first, base, n, size, args[2].Type().Underlying().(*types.Slice).Elem())
}

// declareColumn records the layout of one slice with an element per lane.
func (v *Executor) declareColumn(first int, base, n, size int64, elem types.Type) {
	if n < 2 {
		panic(fmt.Sprintf("Lanes needs at least two elements, got %d", n))
	}
	if first < 0 || first > len(v.actors)-int(n) {
		panic(fmt.Sprintf("Lanes actors %d..%d are outside the %d registered actors", first, first+int(n)-1, len(v.actors)))
	}
	l := v.indexed
	if l == nil {
		l = &lanes{first: first, n: int(n), frames: map[[2]int64]laneFrame{}, classes: map[string]ModelState{}}
		v.indexed = l
	}
	if l.first != first || l.n != int(n) {
		panic("Lanes ranges must match")
	}
	for _, col := range l.columns {
		if col.base < base+n*size && base < col.base+n*col.size {
			panic("overlapping Lanes")
		}
	}
	l.columns = append(l.columns, object{base, size, elem})
}

// findCaptures separates shared words from private storage and identifies
// actor-specific captures. It returns why symmetry is unsafe, if it is.
func (p *program) findCaptures(s *image) string {
	l := p.indexed
	for addr := int64(1); addr < s.fixedEnd; addr++ {
		private := false
		for _, c := range l.columns {
			private = private || addr >= c.base && addr < c.base+c.size*int64(l.n)
		}
		for _, c := range p.scratchRanges {
			private = private || addr >= c.base && addr < c.base+c.size
		}
		if !private {
			l.shared = append(l.shared, addr)
		}
	}
	// Only normalize a captured index when the same free variable in
	// every closure holds that actor's position. Ordinary ints can also
	// represent counts or offsets, so leave their registers untouched.
	l.captures = make([]int64, l.n)
	first := s.actors[l.first].clone()
	if len(first.frames) != 1 {
		return ""
	}
	f := first.frames[0]
	capture := -1
	for j, free := range f.fn.FreeVars {
		ptr, ok := free.Type().(*types.Pointer)
		if !ok || !types.Identical(ptr.Elem().Underlying(), types.Typ[types.Int]) {
			continue
		}
		named, _ := ptr.Elem().(*types.Named)
		var base int64
		addrs := make([]int64, l.n)
		for i := range l.n {
			t := s.actors[l.first+i].clone()
			if len(t.frames) != 1 || t.frames[0].fn != f.fn {
				return ""
			}
			addr := t.frames[0].regs[j]
			if addr <= 0 || addr >= s.fixedEnd {
				break
			}
			// A subslice can omit a distinguished actor at the front.
			// Its members may still use absolute actor numbers.
			if i == 0 && named != nil && s.load(addr) == int64(l.first) {
				base = int64(l.first)
			}
			if s.load(addr) != base+int64(i) {
				break
			}
			addrs[i] = addr
		}
		if addrs[l.n-1] == 0 {
			continue
		}
		// A loop counter often sits next to a named index converted
		// from it. The named type states the intent, so prefer it.
		if capture >= 0 {
			if (named != nil) == (l.id != nil) {
				return fmt.Sprintf("ambiguous actor indices %s and %s", f.fn.FreeVars[capture].Name(), free.Name())
			}
			if named == nil {
				continue
			}
		}
		capture = j
		l.captures = addrs
		l.id, l.idBase = nil, 0
		if named != nil {
			l.id, l.idBase = named, base
		}
	}
	if capture < 0 {
		return ""
	}
	return p.laneIndexing(s, f, capture)
}

// laneIndexing checks how the actor's closure, the closures nested in it and
// the functions it calls use the actor's index. Workers trade places only if
// renaming their indices changes nothing, so the index may select a Lanes or
// Scratch slice, take part in arithmetic and be compared with another index.
// Other storage indexed by the actor stays in place when actors are permuted,
// and a comparison with a constant or a value that leaves the code this check
// reads can tell the workers apart. Subscripts in called functions select
// storage that this check cannot see, so it does not check them.
func (p *program) laneIndexing(s *image, f frame, capture int) string {
	l := p.indexed
	// declared reports whether a captured slice overlaps lane-owned
	// storage. Pointers into another lane fail when the key is built.
	declared := func(x ssa.Value, regs map[*ssa.FreeVar]int) bool {
		load, ok := x.(*ssa.UnOp)
		if !ok || load.Op != token.MUL {
			return false
		}
		free, ok := load.X.(*ssa.FreeVar)
		reg, captured := regs[free]
		if !ok || !captured {
			return false
		}
		if _, slice := free.Type().(*types.Pointer).Elem().Underlying().(*types.Slice); !slice {
			return false
		}
		id := s.load(f.regs[reg])
		if id <= 0 || id >= int64(len(p.values)) || len(p.values[id]) != 3 {
			return false
		}
		h := p.values[id]
		end := h[0] + h[1]*width(load.Type().Underlying().(*types.Slice).Elem())
		for _, c := range l.columns {
			if h[0] < c.base+c.size*int64(l.n) && c.base < end {
				return true
			}
		}
		for _, c := range p.scratchRanges {
			if h[0] < c.base+c.size && c.base < end {
				return true
			}
		}
		return false
	}
	type visit struct {
		fn           *ssa.Function
		free, params uint64
		called       bool
	}
	visited := map[visit]bool{}
	// check reads fn. regs gives the setup registers of its free variables,
	// addrs the free variables that hold the address of an index, and
	// params the parameters that hold an index.
	var check func(fn *ssa.Function, regs map[*ssa.FreeVar]int, addrs, params map[ssa.Value]bool, called bool) string
	check = func(fn *ssa.Function, regs map[*ssa.FreeVar]int, addrs, params map[ssa.Value]bool, called bool) string {
		key := visit{fn: fn, called: called}
		for i, v := range fn.FreeVars {
			if addrs[v] && i < 64 {
				key.free |= 1 << i
			}
		}
		for i, v := range fn.Params {
			if params[v] && i < 64 {
				key.params |= 1 << i
			}
		}
		if visited[key] {
			return ""
		}
		visited[key] = true
		derived, addr := map[ssa.Value]bool{}, map[ssa.Value]bool{}
		maps.Copy(derived, params)
		maps.Copy(addr, addrs)
		for free, reg := range regs {
			addr[free] = addr[free] || reg == capture
		}
		for changed := true; changed; {
			changed = false
			for _, b := range fn.Blocks {
				for _, ins := range b.Instrs {
					if st, ok := ins.(*ssa.Store); ok {
						if _, local := st.Addr.(*ssa.Alloc); local && derived[st.Val] && !addr[st.Addr] {
							addr[st.Addr], changed = true, true
						}
						continue
					}
					v, ok := ins.(ssa.Value)
					if !ok || derived[v] {
						continue
					}
					mark := l.id != nil && types.Identical(v.Type(), l.id)
					switch x := v.(type) {
					case *ssa.UnOp:
						mark = mark || x.Op == token.MUL && addr[x.X] || x.Op != token.MUL && derived[x.X]
					case *ssa.Convert:
						mark = mark || derived[x.X]
					case *ssa.ChangeType:
						mark = mark || derived[x.X]
					case *ssa.BinOp:
						mark = mark || !comparison(x.Op) && (derived[x.X] || derived[x.Y])
					case *ssa.Phi:
						mark = mark || slices.ContainsFunc(x.Edges, func(e ssa.Value) bool { return derived[e] })
					}
					if mark {
						derived[v], changed = true, true
					}
				}
			}
		}
		for _, b := range fn.Blocks {
			for _, ins := range b.Instrs {
				pos := fn.Prog.Fset.Position(ins.Pos())
				if !pos.IsValid() {
					pos = fn.Prog.Fset.Position(fn.Pos())
				}
				at := fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
				if mc, ok := ins.(*ssa.MakeClosure); ok {
					inner := map[*ssa.FreeVar]int{}
					held := map[ssa.Value]bool{}
					callee := mc.Fn.(*ssa.Function)
					for k, bound := range mc.Bindings {
						if free, ok := bound.(*ssa.FreeVar); ok {
							if reg, ok := regs[free]; ok {
								inner[callee.FreeVars[k]] = reg
							}
						}
						if addr[bound] {
							held[callee.FreeVars[k]] = true
						} else if derived[bound] {
							return at + ": a closure captures a copy of the actor index"
						}
					}
					if reason := check(callee, inner, held, nil, called); reason != "" {
						return reason
					}
					continue
				}
				uses := false
				for _, op := range ins.Operands(nil) {
					uses = uses || *op != nil && (derived[*op] || addr[*op])
				}
				if !uses {
					continue
				}
				switch x := ins.(type) {
				case *ssa.IndexAddr, *ssa.Slice, *ssa.Index, *ssa.Lookup, *ssa.MapUpdate:
					var coll ssa.Value
					switch x := x.(type) {
					case *ssa.IndexAddr:
						coll = x.X
						if called || declared(x.X, regs) {
							continue
						}
					case *ssa.Slice:
						coll = x.X
						if derived[x.X] {
							return at + ": the actor index is sliced"
						}
						if called || declared(x.X, regs) {
							continue
						}
					case *ssa.Index:
						coll = x.X
					case *ssa.Lookup:
						coll = x.X
					case *ssa.MapUpdate:
						if derived[x.Value] {
							return at + ": the actor index is stored in a map"
						}
						coll = x.Map
					}
					if called {
						continue
					}
					if load, ok := coll.(*ssa.UnOp); ok && load.Op == token.MUL {
						coll = load.X
					}
					what := "storage"
					switch coll.(type) {
					case *ssa.FreeVar, *ssa.Global, *ssa.Parameter:
						what = coll.Name()
					}
					return fmt.Sprintf("%s: %s indexed by the actor is not declared with Lanes or Scratch", at, what)
				case *ssa.BinOp:
					if comparison(x.Op) && !(derived[x.X] && derived[x.Y]) {
						return at + ": the actor index is compared with a value that is not an actor index"
					}
				case *ssa.Phi:
					if slices.ContainsFunc(x.Edges, func(e ssa.Value) bool { return !derived[e] }) {
						return at + ": the actor index is mixed with another value"
					}
				case *ssa.UnOp, *ssa.Convert, *ssa.ChangeType, *ssa.DebugRef:
				case *ssa.Store:
					if !addr[x.Addr] || !derived[x.Val] {
						return at + ": the actor index is stored where the check does not follow it"
					}
				case ssa.CallInstruction:
					c := x.Common()
					callee := c.StaticCallee()
					if load, ok := c.Value.(*ssa.UnOp); ok && callee == nil && load.Op == token.MUL && !cancelFunc(c.Value.Type()) {
						// A closure that setup stored in a captured variable.
						if free, ok := load.X.(*ssa.FreeVar); ok {
							if reg, ok := regs[free]; ok {
								if id := s.load(f.regs[reg]); id > 0 && id < int64(len(p.values)) && len(p.values[id]) > 0 && p.values[id][0] >= 0 && p.values[id][0] < int64(len(p.list)) {
									callee = p.list[p.values[id][0]].fn
								}
							}
						}
					}
					if callee == nil || c.IsInvoke() || len(callee.Blocks) == 0 || intrinsic(callee) != "" || p.replacements[callee] != nil || addr[c.Value] || derived[c.Value] {
						return at + ": the actor index is passed to a call that the check does not follow"
					}
					args := c.Args
					if len(args) != len(callee.Params) {
						return at + ": the actor index is passed to a call that the check does not follow"
					}
					held := map[ssa.Value]bool{}
					for i, a := range args {
						if addr[a] {
							return at + ": the address of the actor index is passed to a call"
						}
						if derived[a] {
							held[callee.Params[i]] = true
						}
					}
					inner := map[*ssa.FreeVar]int{}
					freeAddrs := map[ssa.Value]bool{}
					if mc, ok := c.Value.(*ssa.MakeClosure); ok {
						for k, bound := range mc.Bindings {
							if addr[bound] {
								freeAddrs[callee.FreeVars[k]] = true
							}
						}
					}
					if reason := check(callee, inner, freeAddrs, held, true); reason != "" {
						return reason
					}
				default:
					return fmt.Sprintf("%s: the actor index flows into %s, which the check does not follow", at, strings.TrimPrefix(fmt.Sprintf("%T", ins), "*ssa."))
				}
			}
		}
		return ""
	}
	regs := map[*ssa.FreeVar]int{}
	for j, free := range f.fn.FreeVars {
		regs[free] = j
	}
	return check(f.fn, regs, nil, nil, false)
}

// comparison reports whether op compares two values.
func comparison(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}

// laneFrame is a saved continuation relative to its lane and the other lanes it
// names.
type laneFrame struct {
	id   int64
	pins laneSet
}

// relative encodes a suspended frame relative to its lane so equivalent actors
// can share a key.
func (s *image) relative(t *thread, index int) laneFrame {
	if t.frameID == 0 {
		return laneFrame{}
	}
	l := s.indexed
	k := [2]int64{t.frameID, int64(index)}
	if f, ok := l.frames[k]; ok {
		return f
	}
	// The waits can change without the frame, so laneActor adds them.
	local := (thread{started: t.started, frameID: t.frameID, wake: t.wake, frames: t.frames, stack: t.stack, gate: t.gate, variants: t.variants}).clone()
	pins := s.actorRefs(l.first+index, &local)
	s.save(&local)
	l.frames[k] = laneFrame{local.frameID, pins}
	s.retained += 32
	return l.frames[k]
}

// laneActor returns the identity of a lane's actor relative to its lane and
// the other lanes it names. A mutex or condition in the actor's own slot moves
// with it.
func (s *image) laneActor(index int) (actorKey, laneSet) {
	id := s.indexed.first + index
	t := s.actors[id]
	f := s.relative(&t, index)
	t.frameID = f.id
	if t.mutex|t.cond|t.signal|t.join|t.held != 0 {
		s.naming(id, &f.pins).waits(&t)
	}
	return t.key(), f.pins
}

// laneKey combines a lane's continuation and private data into one identity. It
// also returns the other lanes that the lane names.
func (s *image) laneKey(index int) (int64, laneSet) {
	l := s.indexed
	var buf [24]int64
	key, pins := s.laneActor(index)
	actor := key.words()
	values := append(buf[:0], actor[:]...)
	for _, column := range l.columns {
		for j := range column.size {
			values = append(values, s.load(column.base+int64(index)*column.size+j))
		}
	}
	pins |= s.slotRefs(index, values[len(actor):])
	values = s.ownKey(index, append(values, l.shapes[index]), &pins)
	return s.pack(values...), pins
}

// laneEntry keeps the original actor order alongside the sorted identities
// used for comparison.
type laneEntry struct {
	s      *image
	skip   uint64
	known  bool
	shared int64
	// lanes holds the identity of each lane by itself and the lanes it
	// names, and pins all lanes that anything names. ids adds the position
	// of each pinned lane.
	lanes  []laneFrame
	pins   laneSet
	ids    []int64
	sorted []int64
	spare  *image
	saved  thread
	actor  int
	undo   []cell
}

// unchangedLane reports whether lane i can reuse its parent's identity.
func (s *image) unchangedLane(parent *laneEntry, i int) bool {
	if parent.ids == nil || s.flat == nil {
		return false
	}
	l := s.indexed
	id := l.first + i
	if compareThreads(s.actors[id], parent.s.actors[id]) != 0 {
		return false
	}
	for _, col := range l.columns {
		start := col.base + int64(i)*col.size
		if !slices.Equal(s.flat[start:start+col.size], parent.s.flat[start:start+col.size]) {
			return false
		}
	}
	for _, w := range l.own[i] {
		if s.flat[w.addr] != parent.s.flat[w.addr] {
			return false
		}
	}
	for _, tm := range l.timers[i] {
		if s.timers[tm.index] != parent.s.timers[tm.index] {
			return false
		}
	}
	return true
}

// orbitKey appends the sorted lane identities and the identity of the shared
// state to keys, or returns nil when a full snapshot is needed.
func (s *image) orbitKey(e, parent *laneEntry, keys []int64) []int64 {
	if s.failure != "" {
		return nil
	}
	s.laneIDs(e, parent)
	for i, id := range e.ids {
		if slices.Contains(e.ids[:i], id) {
			e.skip |= 1 << (s.indexed.first + i)
		}
	}
	e.sorted = append(e.sorted[:0], e.ids...)
	slices.Sort(e.sorted)
	return append(append(keys, e.sorted...), e.shared)
}

// laneIDs identifies the shared state and each lane.
func (s *image) laneIDs(e, parent *laneEntry) {
	l := s.indexed
	var memory [128]int64
	shared := memory[:0]
	for i := range s.actors {
		if i < l.first || i >= l.first+l.n {
			shared = append(shared, int64(s.actorID(&s.actors[i])))
		}
	}
	shared = append(shared, s.now)
	for _, addr := range l.shared {
		shared = append(shared, s.load(addr))
	}
	// Treat timers and the moving heap as shared. Only declared columns
	// and actor continuations move with a lane. Object boundaries and
	// types affect how the collector follows pointers on the next step.
	if len(s.timers) > 0 || len(s.objects) > s.fixed {
		shared = append(shared, int64(len(s.timers)))
		for _, tm := range s.timers {
			shared = append(shared, tm.callback, tm.due, tm.handle, tm.period, tm.ctx)
		}
		for _, obj := range s.objects[s.fixed:] {
			shared = append(shared, obj.size, s.layoutID(obj.elem))
			for addr := obj.base; addr < obj.base+obj.size; addr++ {
				shared = append(shared, s.load(addr))
			}
		}
	}
	e.shared = s.pack(shared...)
	e.pins = s.sharedPins(e.shared)
	e.lanes = e.lanes[:0]
	for i := range l.n {
		var lane laneFrame
		if parent != nil && s.unchangedLane(parent, i) {
			lane = parent.lanes[i]
		} else {
			lane.id, lane.pins = s.laneKey(i)
		}
		e.lanes = append(e.lanes, lane)
		e.pins |= lane.pins
	}
	e.ids = e.ids[:0]
	for i, lane := range e.lanes {
		if e.pins>>i&1 != 0 {
			lane.id = s.pack(lane.id, int64(i))
		}
		e.ids = append(e.ids, lane.id)
	}
}

// indexedReduction installs symmetry reduction for the declared group of
// indexed actors.
func (p *program) indexedReduction(m *Machine[ModelState]) {
	l := p.indexed
	if reason := p.findCaptures(p.view(m.Initial)); reason != "" {
		m.symmetryReason = "Lanes: " + reason
		return
	}
	if l.n > 64 {
		m.symmetryReason = "Lanes: more than 64 workers"
		return
	}
	p.view(m.Initial).findLaneRefs()
	m.Canonical = func(id ModelState) ModelState {
		p.mu.Lock()
		defer p.mu.Unlock()
		var buf [65]int64
		key := p.key(p.view(id).orbitKey(new(laneEntry), nil, buf[:0]))
		if len(key) == 0 {
			return id
		}
		if canon, ok := l.classes[string(key)]; ok {
			return canon
		}
		p.retained += int64(len(key))
		l.classes[string(key)] = id
		return id
	}
	// The search asks about every actor of a state in turn, so keep the
	// lanes of the last state.
	var last laneEntry
	var lastState ModelState
	cached := false
	m.Representative = func(state ModelState, id int) bool {
		i := id - l.first
		if i <= 0 || i >= l.n {
			return true
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if !cached || state != lastState {
			p.view(state).laneIDs(&last, nil)
			lastState, cached = state, true
		}
		return !slices.Contains(last.ids[:i], last.ids[i])
	}

	m.symmetryReason = fmt.Sprintf("actors %d..%d, %d indexed slices, %d scratch slices", l.first, l.first+l.n-1, len(l.columns), len(p.scratchRanges))
	if l.inferred != "" {
		m.symmetryReason += ", inferred " + l.inferred
	}
	if l.captures[0] != 0 {
		m.symmetryReason += ", consecutive index captures"
	}
	if l.id != nil {
		m.symmetryReason += ", live " + l.id.String() + " registers"
	}
	if l.scan != "" {
		m.symmetryReason += ", but no states merge because an actor visits the workers over several steps at " + l.scan
	}
	// Lane checks see only the actor closure. Verify compares the
	// reduced search with the full graph.
	m.symmetryReason += "; confirm new Lanes declarations with Verify, which checks the declared swaps but not the lane walk"
	// Representative already skips a worker with the key of an earlier one.
	// The entry order of Interchangeable would also hold back a worker
	// whose slot or captured data differs before its first step.
	m.exchange = append(m.exchange, actorRange{l.first, l.n})
	m.bindSymmetricWalk(p.laneWalk)
}

// laneWalk keeps runnable images on the recursion path and interns sorted keys
// separately so back edges preserve actor numbering.
func (p *program) laneWalk() Machine[ModelState] {
	p.mu.Lock()
	defer p.mu.Unlock()
	root := p.view(0).fork(-1)
	if p.fixedEnd <= flatLimit {
		mem := make([]int64, p.fixedEnd)
		for addr := range p.fixedEnd {
			mem[addr] = root.load(addr)
		}
		root.flat = mem
	}
	var work workspace
	// Context cancellation and timer expiry write through an Executor
	// without the workspace, so the cache would not record those writes.
	if root.flat != nil && !p.guarded && !p.hasBacking && len(p.checks)+len(p.typeChecks) == 0 && !p.interpret && !p.contexts && !p.timed {
		work.cache.byEntry = make(map[entryPoint][]transition)
	}
	return p.walkFrom(root, newOrbitSet(), &work)
}

// walkFrom forks the current image for a worker with its own path and undo
// log. The program lock protects the shared tables, cache and bitmap.
// Forked walkers also share work, including its step buffers and conflict
// flags, so every use of work must hold p.mu.
func (p *program) walkFrom(root *image, seen *orbitSet, work *workspace) Machine[ModelState] {
	path := []laneEntry{{s: root}}
	var keys [65]int64
	root.orbitKey(&path[0], nil, keys[:0])
	m := newModelMachine(len(root.actors))
	// Snapshots here are path depths, so they cannot serve as state IDs.
	m.stateID = nil
	// Every cached write first runs through Store on a cache miss.
	// Group corresponding lane fields so renaming actors cannot
	// hide a write to an input of an earlier reduction.
	l := p.indexed
	m.startTogether = func() bool {
		if work.cache.byEntry == nil || root.delay() != 0 || len(root.timers) != 0 || len(root.actors) > 64 {
			return false
		}
		work.starts = make([]bool, len(root.flat))
		work.changed = make([]bool, len(root.flat))
		work.owner = make([]int, len(root.flat))
		work.group = make([]int64, len(root.flat))
		for addr := range work.group {
			work.group[addr] = int64(addr)
		}
		for _, col := range l.columns {
			for i := range l.n {
				for j := range col.size {
					addr := col.base + int64(i)*col.size + j
					work.owner[addr] = l.first + i + 1
					work.group[addr] = col.base + j
				}
			}
		}
		return true
	}
	m.startConflict = func() bool { return work.conflict }
	m.forkWalk = func(d ModelState) Machine[ModelState] {
		p.mu.Lock()
		defer p.mu.Unlock()
		next := new(image)
		work.fork(next, path[d].s)
		return p.walkFrom(next, seen, work)
	}
	m.leave = func(d ModelState) {
		e := &path[d]
		if e.spare == nil {
			return
		}
		e.s.actors[e.actor] = e.saved
		for _, c := range e.undo {
			e.s.flat[c.addr] = c.value
		}
		e.s, e.spare = e.spare, nil
	}
	m.Resume = func(d ModelState, c Choice) ModelState {
		p.mu.Lock()
		defer p.mu.Unlock()
		if int(d)+1 == len(path) {
			path = append(path, laneEntry{s: new(image)})
		}
		e := &path[d+1]
		e.skip = 0
		n := e.s
		prev := &path[d]
		tr, k := work.lookup(prev.s, c)
		index := c.Actor - p.indexed.first
		effect := tr.effectFor(prev, index)
		if effect != nil && effect.matches(prev, index) {
			e.replay(prev, tr, effect, c.Actor, seen)
			if work.starts != nil && !e.known {
				work.preferLocal(e, c.Actor)
			}
			return d + 1
		}
		work.fork(n, prev.s)
		var layout int64
		if tr != nil {
			tr.apply(n, c.Actor)
		} else {
			work.actor = c.Actor + 1
			layout = work.step(n, prev.s, c, k)
			if work.starts != nil && (c.Actor < 0 || len(n.timers) > 0) {
				work.conflict = true
			}
			if work.starts != nil && int(d) < l.n {
				if work.record == nil || n.failure != "" || n.actors[c.Actor].mutex == 0 || n.actors[c.Actor].gate != "lock" || len(n.objects) != n.fixed || !slices.Equal(n.flat, prev.s.flat) {
					work.conflict = true
				} else {
					for _, addr := range work.record.touched {
						if addr >= int64(len(work.starts)) {
							work.conflict = true
							break
						}
						work.starts[work.group[addr]] = true
						work.owner[addr] = 0
					}
				}
			}
		}
		key := n.orbitKey(e, prev, keys[:0])
		if key == nil {
			e.ids = nil
			e.known = seen.snapshot(append([]byte{0}, n.snapshotKey(layout)...))
		} else {
			// With a pinned lane in either state, other lanes decide
			// whether the lanes named by this step stay pinned.
			if effect != nil && e.pins == 0 {
				*effect = laneEffect{prev.shared, prev.lane(index), e.shared, e.lane(index)}
			}
			e.known = seen.visit(p, key)
		}
		return d + 1
	}
	m.seenOnResume = func(d ModelState) bool { return path[d].known }
	m.Representative = func(d ModelState, i int) bool {
		if work.starts != nil && int(d) < l.n {
			return i == l.first+int(d)
		}
		return path[d].skip&(1<<i) == 0
	}
	m.Offer = func(d ModelState, i int) (string, int) {
		s := path[d].s
		if s.flat == nil || p.guarded || p.hasBacking {
			p.mu.Lock()
			defer p.mu.Unlock()
		}
		return s.offer(i)
	}
	// Machine.Check promises to run on known states too. This walk is
	// used only while Check is the model's own state predicate, which
	// already passed for an equivalent state, so known states skip it.
	m.Check = func(d ModelState) error {
		if work.conflict {
			return fmt.Errorf("actor entry depends on mutable state")
		}
		if path[d].known {
			return nil
		}
		return path[d].s.checkError()
	}
	m.Terminal = func(d ModelState) error { return path[d].s.terminal() }
	m.storage = func() (int64, int64, int64) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.retained, seen.bytes, work.cache.payload
	}
	m.StorageBytes = func() int64 { a, b, c := m.storage(); return a + b + c }
	if p.timed {
		m.Delay = func(d ModelState) time.Duration {
			// A paged heap refers to the shared page table. Checking
			// ticker receivers may also inspect saved continuations.
			s := path[d].s
			if s.flat == nil || p.guarded || p.hasBacking {
				p.mu.Lock()
				defer p.mu.Unlock()
			}
			return s.delay()
		}
	}
	return m
}

// lane returns the saved identity of a lane, or zero outside the group.
func (e *laneEntry) lane(index int) int64 {
	if index < 0 || index >= len(e.ids) {
		return 0
	}
	return e.ids[index]
}

// effectFor finds a cached successor whose inputs still match this lane.
func (tr *transition) effectFor(prev *laneEntry, index int) *laneEffect {
	if tr == nil || !tr.local || prev.ids == nil || prev.pins != 0 {
		return nil
	}
	// After checking every input, a lane-only write gives the same
	// successor lane even when unrelated shared data changed.
	if tr.private {
		effect := &tr.effect[0]
		if effect.lane == prev.lane(index) {
			effect.shared, effect.nextShared = prev.shared, prev.shared
		}
		return effect
	}
	return &tr.effect[(prev.shared^prev.lane(index))%int64(len(tr.effect))]
}

// matches checks the shared state and the selected lane against a cached step.
func (effect *laneEffect) matches(prev *laneEntry, index int) bool {
	return effect.shared == prev.shared && effect.lane == prev.lane(index)
}

// replay materializes a cached thread and its writes only when the search
// descends into a new state.
func (e *laneEntry) replay(prev *laneEntry, tr *transition, effect *laneEffect, actor int, seen *orbitSet) {
	p := prev.s.program
	e.sorted = slices.Grow(e.sorted[:0], len(prev.sorted)+1)
	e.sorted = append(e.sorted, prev.sorted...)
	if effect.lane != effect.nextLane {
		replaceSorted(e.sorted, effect.lane, effect.nextLane)
	}
	e.shared = effect.nextShared
	e.known = seen.visit(p, append(e.sorted, e.shared))
	if e.known {
		return
	}
	// Neither state pins a lane.
	e.pins = 0
	e.ids = append(e.ids[:0], prev.ids...)
	e.lanes = append(e.lanes[:0], prev.lanes...)
	if effect.lane != 0 {
		index := actor - p.indexed.first
		e.ids[index], e.lanes[index] = effect.nextLane, laneFrame{id: effect.nextLane}
	}
	// The parent cannot run while this branch is active. Borrow its
	// image until Leave and save just the overwritten cells and actor.
	e.spare, e.s = e.s, prev.s
	e.actor, e.saved = actor, e.s.actors[actor]
	e.undo = e.undo[:0]
	for _, c := range tr.writes {
		e.undo = append(e.undo, cell{c.addr, e.s.flat[c.addr]})
	}
	tr.apply(e.s, actor)
	for i, id := range e.ids {
		if slices.Contains(e.ids[:i], id) {
			e.skip |= 1 << (p.indexed.first + i)
		}
	}
}

// replaceSorted moves one changed key through the sorted slice, preserving
// duplicates.
func replaceSorted(ids []int64, old, next int64) {
	i, _ := slices.BinarySearch(ids, old)
	for i > 0 && ids[i-1] > next {
		ids[i] = ids[i-1]
		i--
	}
	for i+1 < len(ids) && ids[i+1] < next {
		ids[i] = ids[i+1]
		i++
	}
	ids[i] = next
}

// preferLocal favors a read-only step that returns to the same mutex when no
// other actor can change its inputs. A conflicting write restarts the search.
// Requiring the sorted key to increase rules out cycles of forced steps.
func (w *workspace) preferLocal(e *laneEntry, actor int) {
	s := e.s
	index := actor - s.indexed.first
	if index < 0 || index >= len(e.ids) {
		return
	}
	t := &s.actors[actor]
	if t.mutex == 0 || t.cond != 0 || t.gate != "lock" || s.flat[t.mutex] != 0 {
		return
	}
	tr, _ := w.lookup(s, Choice{Actor: actor})
	if tr == nil || len(tr.writes) != 0 || tr.next.mutex != t.mutex || tr.next.gate != "lock" || tr.next.cond != 0 {
		return
	}
	effect := tr.effectFor(e, index)
	if effect == nil || !effect.matches(e, index) || effect.nextLane <= effect.lane {
		return
	}
	for _, c := range tr.inputs {
		if c.addr != t.mutex && (w.changed[w.group[c.addr]] || w.owner[c.addr] != 0 && w.owner[c.addr] != actor+1) {
			return
		}
	}
	for _, c := range tr.inputs {
		if c.addr != t.mutex {
			w.starts[w.group[c.addr]] = true
		}
	}
	e.skip = ^(uint64(1) << actor)
}

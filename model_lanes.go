package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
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
	frames   map[[2]int64]int64
	classes  map[string]ModelState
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
		l = &lanes{first: first, n: int(n), frames: map[[2]int64]int64{}, classes: map[string]ModelState{}}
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

// laneIndexing checks that every subscript computed from the actor's index
// in its closure, or in closures nested in it, selects a Lanes or Scratch
// slice. Other storage indexed by the actor stays in place when actors are
// permuted, so the sorted key would merge states that behave differently.
// The index is followed through arithmetic, conversions and phis only, not
// through calls, struct fields, interfaces, tuple results or locals whose
// address is taken.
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
	var check func(fn *ssa.Function, regs map[*ssa.FreeVar]int) string
	check = func(fn *ssa.Function, regs map[*ssa.FreeVar]int) string {
		derived := map[ssa.Value]bool{}
		for changed := true; changed; {
			changed = false
			for _, b := range fn.Blocks {
				for _, ins := range b.Instrs {
					v, ok := ins.(ssa.Value)
					if !ok || derived[v] {
						continue
					}
					mark := l.id != nil && types.Identical(v.Type(), l.id)
					switch x := v.(type) {
					case *ssa.UnOp:
						free, _ := x.X.(*ssa.FreeVar)
						reg, ok := regs[free]
						mark = mark || x.Op == token.MUL && free != nil && ok && reg == capture || x.Op != token.MUL && derived[x.X]
					case *ssa.Convert:
						mark = mark || derived[x.X]
					case *ssa.ChangeType:
						mark = mark || derived[x.X]
					case *ssa.BinOp:
						mark = mark || derived[x.X] || derived[x.Y]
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
				var x, index ssa.Value
				switch op := ins.(type) {
				case *ssa.IndexAddr:
					if declared(op.X, regs) {
						continue
					}
					x, index = op.X, op.Index
				case *ssa.Index:
					x, index = op.X, op.Index
				case *ssa.Lookup:
					x, index = op.X, op.Index
				case *ssa.MapUpdate:
					x, index = op.Map, op.Key
				case *ssa.MakeClosure:
					inner := map[*ssa.FreeVar]int{}
					for k, bound := range op.Bindings {
						if free, ok := bound.(*ssa.FreeVar); ok {
							if reg, ok := regs[free]; ok {
								inner[op.Fn.(*ssa.Function).FreeVars[k]] = reg
							}
						}
					}
					if reason := check(op.Fn.(*ssa.Function), inner); reason != "" {
						return reason
					}
				}
				if index != nil && derived[index] {
					if load, ok := x.(*ssa.UnOp); ok && load.Op == token.MUL {
						x = load.X
					}
					what := "storage"
					switch x.(type) {
					case *ssa.FreeVar, *ssa.Global, *ssa.Parameter:
						what = x.Name()
					}
					pos := fn.Prog.Fset.Position(ins.Pos())
					return fmt.Sprintf("%s:%d: %s indexed by the actor is not declared with Lanes or Scratch", filepath.Base(pos.Filename), pos.Line, what)
				}
			}
		}
		return ""
	}
	regs := map[*ssa.FreeVar]int{}
	for j, free := range f.fn.FreeVars {
		regs[free] = j
	}
	return check(f.fn, regs)
}

// lane returns the lane whose column slot holds addr, or -1 for other
// memory.
func (l *lanes) lane(addr int64) int {
	for _, c := range l.columns {
		if addr >= c.base && addr < c.base+int64(l.n)*c.size {
			return int((addr - c.base) / c.size)
		}
	}
	return -1
}

// local maps an address in a column slot of lane index to the same offset
// in lane zero, so equivalent lanes share a key. Other addresses are
// returned unchanged.
func (l *lanes) local(addr int64, index int) int64 {
	for _, c := range l.columns {
		if addr >= c.base && addr < c.base+int64(l.n)*c.size && (addr-c.base)/c.size == int64(index) {
			return c.base + (addr-c.base)%c.size
		}
	}
	return addr
}

// waitAddress maps the mutex, condition or signal an actor waits on like
// local. One in another lane's slot would stay an absolute address that
// does not move with the lanes, so it is a laneError.
func (l *lanes) waitAddress(addr int64, index int) int64 {
	if owner := l.lane(addr); owner >= 0 && owner != index {
		panic(laneError(fmt.Sprintf("actor %d waits on another lane", index)))
	}
	return l.local(addr, index)
}

// laneError reports a Lanes declaration that the actors break at run time.
// The search returns it as a configuration error instead of a failing
// schedule, because the schedule is valid without symmetry.
type laneError string

func (e laneError) Error() string { return "schedtest: symmetry unavailable: Lanes: " + string(e) }

// relative encodes a suspended frame relative to its lane so equivalent actors
// can share a key.
func (p *program) relative(t thread, index int) int64 {
	if t.frameID == 0 {
		return 0
	}
	l := p.indexed
	k := [2]int64{t.frameID, int64(index)}
	if id, ok := l.frames[k]; ok {
		return id
	}
	local := t.clone()
	for _, f := range local.frames {
		for _, i := range f.keep[f.pc].slots {
			if typ, ptr := f.types[i].Underlying().(*types.Pointer); ptr {
				if special(typ.Elem()) == "github.com/loov/schedtest.Actor" {
					if f.regs[i] == int64(l.first+index+1) {
						f.regs[i] = int64(l.first + 1)
					}
					continue
				}
				x := f.regs[i]
				if x != 0 && x == l.captures[index] {
					f.regs[i] = l.captures[0]
				}
				if owner := l.lane(x); owner >= 0 {
					if owner != index {
						panic(laneError(fmt.Sprintf("actor %d points into another lane", index)))
					}
					f.regs[i] = l.local(x, index)
				}
			}
			if l.id != nil && types.Identical(f.types[i], l.id) {
				if f.regs[i] != l.idBase+int64(index) {
					panic(laneError(fmt.Sprintf("actor %d holds another actor's index", index)))
				}
				f.regs[i] = 0
			}
		}
	}
	p.save(&local)
	l.frames[k] = local.frameID
	return local.frameID
}

// laneKey combines a lane's continuation and private data into one identity.
func (s *image) laneKey(index int) int64 {
	l := s.indexed
	t := s.actors[l.first+index]
	var buf [24]int64
	// A mutex or condition in the actor's own slot moves with it. Held
	// locks keep absolute addresses, which can only keep lanes apart that
	// symmetry would merge.
	key := t.key()
	key.frame = s.relative(t, index)
	key.mutex = l.waitAddress(key.mutex, index)
	key.cond = l.waitAddress(key.cond, index)
	key.signal = l.waitAddress(key.signal, index)
	actor := key.words()
	values := append(buf[:0], actor[:]...)
	for _, column := range l.columns {
		for j := range column.size {
			values = append(values, s.load(column.base+int64(index)*column.size+j))
		}
	}
	return s.pack(values...)
}

// laneEntry keeps the original actor order alongside the sorted identities
// used for comparison.
type laneEntry struct {
	s      *image
	skip   uint64
	known  bool
	shared int64
	ids    []int64
	sorted []int64
	spare  *image
	saved  thread
	actor  int
	undo   []cell
}

// unchangedLane reports whether lane i can reuse its parent's identity.
func (s *image) unchangedLane(parent *laneEntry, i int) bool {
	if parent == nil || parent.ids == nil || s.flat == nil {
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
	return true
}

// orbitKey combines sorted lane identities with shared state, or returns nil
// when a full snapshot is needed.
func (s *image) orbitKey(e, parent *laneEntry, keys []int64) []int64 {
	l := s.indexed
	if s.failure != "" {
		return nil
	}
	if e != nil {
		e.ids = e.ids[:0]
	}
	for i := range l.n {
		var key int64
		if s.unchangedLane(parent, i) {
			key = parent.ids[i]
		} else {
			key = s.laneKey(i)
		}
		if e != nil {
			if slices.Contains(keys, key) {
				e.skip |= 1 << (l.first + i)
			}
			e.ids = append(e.ids, key)
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if e != nil {
		e.sorted = append(e.sorted[:0], keys...)
	}
	var memory [128]int64
	shared := memory[:0]
	for i, t := range s.actors {
		if i < l.first || i >= l.first+l.n {
			shared = append(shared, int64(s.actorID(&t)))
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
	id := s.pack(shared...)
	if e != nil {
		e.shared = id
	}
	return append(keys, id)
}

// indexedReduction installs symmetry reduction for the declared group of
// indexed actors.
func (p *program) indexedReduction(m *Machine[ModelState]) {
	l := p.indexed
	if reason := p.findCaptures(p.view(m.Initial)); reason != "" {
		m.symmetryReason = "Lanes: " + reason
		return
	}
	m.Canonical = func(id ModelState) ModelState {
		p.mu.Lock()
		defer p.mu.Unlock()
		var buf [65]int64
		key := p.key(p.view(id).orbitKey(nil, nil, buf[:0]))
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
	m.Representative = func(state ModelState, id int) bool {
		i := id - l.first
		if i <= 0 || i >= l.n {
			return true
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.view(state)
		key := s.laneKey(i)
		for j := range i {
			if key == s.laneKey(j) {
				return false
			}
		}
		return true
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
	// Lane checks see only the actor closure. Verify compares the
	// reduced search with the full graph.
	m.symmetryReason += "; confirm new Lanes declarations with Verify, which checks the declared swaps but not the lane walk"
	*m = m.Interchangeable(l.first, l.n)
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
			if effect != nil {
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
	if tr == nil || !tr.local || prev.ids == nil {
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
	e.ids = append(e.ids[:0], prev.ids...)
	if effect.lane != 0 {
		e.ids[actor-p.indexed.first] = effect.nextLane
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

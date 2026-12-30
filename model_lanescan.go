package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"

	"github.com/loov/schedtest/internal/compiler/flow"
	"github.com/loov/schedtest/internal/lane"
	"golang.org/x/tools/go/ssa"
)

// laneScan follows the code of every actor to find what the state cannot show.
//
// Workers trade places only if renaming their indices changes nothing. So the
// scan tracks the index of a worker from the variable that holds it and from
// Actor.Index, through locals, fields, closures, calls and results. The only
// use it accepts is to select the worker's own lane, or the other one of two.
// Whatever else the index reaches makes symmetry unavailable, and so does code
// that might read the index where the scan cannot follow.
//
// Actors that run the same code are scanned together. A value that setup fixed
// or that is computed from the index is known for each of them, so an address
// counts as the own lane only if it is that for every one.
//
// Calls are analyzed once for each combination of facts about their arguments.
// What the code stores in variables of its own can reach earlier code, so
// passes repeat until the contents of all variables stay the same.
type laneScan struct {
	*image
	*lane.Facts
	closures map[int64]bool // that setup stored in memory
	// scanned holds the functions with a known caller, and unknown the types of
	// the function values that code calls without the scan knowing which.
	scanned     map[*ssa.Function]bool
	unknown     []types.Type
	hidden      bool // setup data outside the actors' closures leads to an index
	reason      string
	own         map[*ssa.Function]map[int]bool // registers that hold the own index in all calls
	objects     map[laneAllocation]*lane.Object
	allocations []scannedObject // discovery order across passes
	// changed holds the setup words that the actors write, and changedTargets
	// what they write through pointers that the scan does not know. See changes.
	changed        map[int64]bool
	changedTargets []laneTarget
	// converted holds the types behind the pointers that the program converts to
	// another pointer type, as (*T)(&x) does. unsafeSlices tells that it calls
	// unsafe.Slice.
	converted    map[types.Type]bool
	unsafeSlices bool
	unresolved   bool // a worker calls a closure that the scan does not know

	laneGroup
	gaveUp bool // the code is too large
	grew   bool // this pass found more that a later one has to know

	// While quiet, calls only compute results. guess holds those of calls
	// that may still be running, and done the calls whose effects count.
	quiet bool
	guess map[string]*laneCall
	order []string
	// contexts counts the analyses of a function. After too many, as for a
	// recursive sort, wide tells to ignore the values of numbers and which
	// call made a variable.
	contexts map[*ssa.Function]int
	// checkIndex gives the lane for each variable that holds the number of the
	// lane of an invariant that the scan looks at.
	checkIndex map[int64]int
	wide       map[*ssa.Function]bool
	done       map[string]*laneCall
	depth      int

	laneVisits
}

// laneGroup identifies actors that run the same code. It holds their lanes, or
// none for an actor outside the group, and their actor handles.
type laneGroup struct {
	id      int
	members []int
	handles []int64
	// anyone tells that a worker can run the code too.
	anyone bool
	// check tells that the code is an invariant, one for each lane. If it uses
	// its index in another way than to select its lane, no lanes trade places.
	check bool
	// loose tells that any actor can run the code, and not only the worker
	// whose index it uses. The state then has to name the lane.
	loose bool
}

// worker reports whether a worker runs the code.
func (g *laneGroup) worker() bool { return g.members != nil || g.anyone }

// laneCall summarizes a call with certain arguments.
type laneCall struct {
	parks   bool // the call can reach a scheduling point
	acts    bool // the call changes something outside itself
	fails   bool // the call can end the run
	result  *lane.Fact
	running bool
	used    bool // while running
}

// scanLimit bounds the calls that a scan follows.
const scanLimit = 10000

// scanLanes scans the code of all actors. It returns why symmetry is unsafe, if
// it is.
func (s *image) scanLanes(cells map[int64]rootCell) string {
	l := s.indexed
	c := &laneScan{
		image: s, Facts: lane.NewFacts(), objects: map[laneAllocation]*lane.Object{},
		changed: map[int64]bool{},
		wide:    map[*ssa.Function]bool{}, closures: map[int64]bool{},
	}
	c.findConversions()
	c.startVisits()
	for _, r := range cells {
		if r.kind == traceScalar || r.typ == nil {
			continue
		}
		g := s.visiting(func(addr, size int64) int64 {
			for i := range l.captures {
				c.hidden = c.hidden || l.captures[i] != 0 && addr <= l.captures[i] && l.captures[i] < addr+size
			}
			return addr
		})
		g.found = func(id int64) { c.closures[id] = true }
		g.word(r.kind, r.typ, s.load(r.addr))
	}
	for pass := 0; ; pass++ {
		c.reason, c.unresolved = "", false
		c.own, c.scanned = map[*ssa.Function]map[int]bool{}, map[*ssa.Function]bool{}
		c.guess, c.done, c.order = map[string]*laneCall{}, map[string]*laneCall{}, nil
		c.contexts = map[*ssa.Function]int{}
		c.resetVisits()
		c.grew = false
		c.scanActors()
		for _, obj := range c.allocations {
			c.laneGroup = obj.group
			c.grew = c.Settle(obj.object, c.refuse, c.escape) || c.grew
		}
		if c.gaveUp || !c.grew {
			break
		}
		if pass == 50 {
			c.giveUp()
			break
		}
	}
	l.ownIndex = c.own
	c.finishVisits()
	return c.reason
}

func (c *laneScan) giveUp() {
	c.gaveUp = true
	if c.reason == "" && (c.indexed.captures[0] != 0 || c.unresolved) {
		c.reason = "the code is too large to follow the actor index"
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// width returns the number of actors scanned together.
func (c *laneScan) width() int { return max(1, len(c.members)) }

// scanActors scans the actors and then the timers and closures that setup left
// behind.
func (c *laneScan) scanActors() {
	l := c.indexed
	type root struct {
		fn      *ssa.Function
		members []int
		regs    [][]int64
	}
	var roots []*root
	for id := range c.image.actors {
		t := c.image.actors[id].clone()
		if len(t.frames) == 0 {
			continue
		}
		f := t.frames[0]
		index := id - l.first
		if index < 0 || index >= l.n {
			roots = append(roots, &root{f.fn, nil, [][]int64{f.regs}})
			continue
		}
		i := slices.IndexFunc(roots, func(r *root) bool { return r.members != nil && r.fn == f.fn })
		if i < 0 {
			i = len(roots)
			roots = append(roots, &root{fn: f.fn})
		}
		roots[i].members = append(roots[i].members, index)
		roots[i].regs = append(roots[i].regs, f.regs)
	}
	enter := func(r *root) []*lane.Fact {
		c.laneGroup = laneGroup{id: c.id + 1, members: r.members}
		for _, i := range r.members {
			c.handles = append(c.handles, actorHandle(l.first+i))
		}
		var facts []*lane.Fact
		for j, v := range r.fn.FreeVars {
			vals := make([]int64, len(r.regs))
			for i := range vals {
				vals[i] = r.regs[i][j]
			}
			facts = append(facts, c.known(vals, v.Type()))
		}
		return facts
	}
	c.id = 0
	for _, r := range roots {
		free := enter(r)
		var args []*lane.Fact
		for j, v := range r.fn.Params {
			vals := make([]int64, len(r.regs))
			for i := range vals {
				vals[i] = r.regs[i][len(free)+j]
			}
			args = append(args, c.known(vals, v.Type()))
		}
		c.call(r.fn, free, args, false)
	}
	check := func(r *root, free, args []*lane.Fact) {
		got := c.call(r.fn, free, args, false)
		if got.result != nil && c.Holds(got.result) {
			c.visits(position(r.fn.Blocks[0].Instrs[0]))
		}
	}
	for _, ids := range c.checkGroups() {
		r := &root{fn: c.list[c.values[ids[0]][0]].fn}
		for k, id := range ids {
			r.regs = append(r.regs, c.values[id][1:])
			if len(ids) > 1 {
				r.members = append(r.members, k)
			}
		}
		c.checkIndex = nil
		if len(ids) > 1 {
			c.checkIndex = c.lanesOf(ids)
		}
		free := enter(r)
		c.check = len(ids) > 1
		check(r, free, nil)
	}
	c.checkIndex, c.check = nil, false
	// The invariant of a type looks at each value of it. Those inside the slots
	// belong together, like the workers do.
	for _, tc := range c.typeChecks {
		r := &root{fn: c.list[tc.fn].fn}
		vals := []int64{tc.addr}
		if lane, _ := l.column(tc.addr); lane > 0 {
			continue // found with the first slot
		} else if lane == 0 {
			i := slices.IndexFunc(l.columns, func(o object) bool { return tc.addr >= o.base && tc.addr < o.base+o.size })
			vals = nil
			for k := range l.n {
				r.members = append(r.members, k)
				vals = append(vals, tc.addr+int64(k)*l.columns[i].size)
			}
		}
		enter(r)
		check(r, nil, []*lane.Fact{c.known(vals, r.fn.Params[0].Type())})
	}
	// A closure that captures the index of a worker is part of its lane.
	// Another actor, a timer or code that the scan does not follow can run it.
	var closures []int64
	for _, tm := range c.timers {
		closures = append(closures, tm.callback)
	}
	closures = slices.AppendSeq(closures, maps.Keys(c.closures))
	slices.Sort(closures[len(c.timers):])
	for k, id := range closures {
		if id <= 0 || c.values[id][0] == stopCallback {
			continue
		}
		data := c.values[id]
		fn := c.list[data[0]].fn
		r := &root{fn, nil, [][]int64{data[1:]}}
		for _, x := range data[1:] {
			if i := c.capture(x); i >= 0 {
				r.members = []int{i}
			}
		}
		// Code that calls it by name gets the result that the scan knows.
		named := c.scanned[fn] && !slices.ContainsFunc(c.unknown, func(t types.Type) bool {
			return types.Identical(t, types.NewSignatureType(nil, nil, nil, fn.Signature.Params(), fn.Signature.Results(), fn.Signature.Variadic()))
		})
		if len(fn.Blocks) == 0 || intrinsicOf(fn) != nil || k >= len(c.timers) && named {
			continue
		}
		free := enter(r)
		c.anyone, c.loose = c.unresolved, true
		c.call(fn, free, nil, true)
	}
}

// checkGroups returns the invariants to scan together. Setup can register the
// same one once for every lane. If lanes trade places, one of them still fails if
// one did before, and the report can only name another lane. The list of such a
// group is in the order of the lanes. Any other invariant is alone.
func (c *laneScan) checkGroups() [][]int64 {
	var groups [][]int64
	same := map[int64][]int{} // indices of the invariants by function
	for i, id := range c.checks {
		fn := c.values[id][0]
		same[fn] = append(same[fn], i)
	}
	for i, id := range c.checks {
		if c.values[id][0] == stopCallback {
			continue // the invariant reports misuse without running actor code
		}
		all := same[c.values[id][0]]
		ids := make([]int64, len(all))
		for k, at := range all {
			ids[k] = c.checks[at]
		}
		if len(all) != c.indexed.n || c.lanesOf(ids) == nil {
			groups = append(groups, []int64{id})
		} else if i == all[0] {
			slices.SortFunc(ids, func(a, b int64) int { return c.laneOf(ids, a) - c.laneOf(ids, b) })
			groups = append(groups, ids)
		}
	}
	return groups
}

// lanesOf returns the variables that hold the numbers of the lanes that some
// closures of one function captured, or nil if the closures differ in more than
// the lane or do not cover each lane once.
func (c *laneScan) lanesOf(ids []int64) map[int64]int {
	index := map[int64]int{}
	seen := make([]bool, c.indexed.n)
	for _, id := range ids {
		lane := c.laneOf(ids, id)
		if lane < 0 || seen[lane] {
			return nil
		}
		seen[lane] = true
		fn := c.list[c.values[id][0]].fn
		for j, v := range fn.FreeVars {
			if x := c.values[id][1+j]; c.differs(ids, j) && c.numberAt(v.Type(), x) {
				index[x] = lane
			}
		}
	}
	return index
}

// differs reports whether closures captured different values at j.
func (c *laneScan) differs(ids []int64, j int) bool {
	return slices.ContainsFunc(ids, func(id int64) bool { return c.values[id][1+j] != c.values[ids[0]][1+j] })
}

// numberAt reports whether t is a pointer to an integer variable and x the
// address of one outside the lanes.
func (c *laneScan) numberAt(t types.Type, x int64) bool {
	ptr, ok := t.Underlying().(*types.Pointer)
	return ok && hasInfo(ptr.Elem(), types.IsInteger) && c.fixedWords([]int64{x}, 1)
}

// laneOf returns the lane that one of some closures is for, or -1. Whatever the
// closures do not share is the number of the lane, a pointer to one word of the
// lane, or a variable that holds one of them and never changes.
func (c *laneScan) laneOf(ids []int64, id int64) int {
	lane := -1
	for j, v := range c.list[c.values[id][0]].fn.FreeVars {
		if !c.differs(ids, j) {
			continue
		}
		at, first := c.values[id][1+j], c.values[ids[0]][1+j]
		ptr, ok := v.Type().Underlying().(*types.Pointer)
		if !ok {
			return -1
		}
		own, offset := c.indexed.column(at)
		_, want := c.indexed.column(first)
		if own < 0 {
			t := ptr.Elem()
			if !c.fixedWords([]int64{at, first}, 1) || c.changes([]int64{at}, 1) {
				return -1
			}
			if _, ok := t.Underlying().(*types.Pointer); ok {
				own, offset = c.indexed.column(c.load(at))
				_, want = c.indexed.column(c.load(first))
			} else if x := c.load(at); hasInfo(t, types.IsInteger) && 0 <= x && x < int64(c.indexed.n) {
				own, offset, want = int(x), 0, 0
			}
		}
		if own < 0 || offset != want || lane >= 0 && lane != own {
			return -1
		}
		lane = own
	}
	return lane
}

// position formats where an instruction is.
func position(ins ssa.Instruction) string {
	fn := ins.Parent()
	pos := fn.Prog.Fset.Position(ins.Pos())
	if !pos.IsValid() {
		pos = fn.Prog.Fset.Position(fn.Pos())
	}
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

// refuse records why symmetry is unavailable. Only the workers have an index.
func (c *laneScan) refuse(ins ssa.Instruction, why string) {
	if c.check {
		c.visits(position(ins))
		return
	}
	if !c.quiet && c.reason == "" {
		c.reason = position(ins) + ": " + why
	}
}

// capture returns the lane whose captured index is at addr, or -1.
func (c *laneScan) capture(addr int64) int {
	if addr <= 0 {
		return -1
	}
	if lane, ok := c.checkIndex[addr]; ok {
		return lane
	}
	return slices.Index(c.indexed.captures, addr)
}

// closureOf returns the function and the captured values of closures that setup
// made, or nil if they differ.
func (c *laneScan) closureOf(ids []int64) (fn *ssa.Function, free []*lane.Fact) {
	for _, id := range ids {
		if id <= 0 || c.values[id][0] < 0 || fn != nil && fn != c.list[c.values[id][0]].fn {
			return nil, nil
		}
		fn = c.list[c.values[id][0]].fn
	}
	for j, v := range fn.FreeVars {
		vals := make([]int64, len(ids))
		for i, id := range ids {
			vals[i] = c.values[id][1+j]
		}
		free = append(free, c.known(vals, v.Type()))
	}
	return fn, free
}

// known returns the fact for a value of type t that setup fixed. The value of a
// number can matter to a worker only through an index, which has a place of
// its own.
func (c *laneScan) known(vals []int64, t types.Type) *lane.Fact {
	return c.Intern(c.typed(*c.fixedValue(vals, t), t))
}

func (c *laneScan) fixedValue(vals []int64, t types.Type) *lane.Fact {
	zero := !slices.ContainsFunc(vals, func(x int64) bool { return x != 0 })
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		if zero {
			return c.Intern(lane.Fact{Null: true})
		}
		if c.traceKind(u.Elem()) == traceHandle {
			return c.Intern(lane.Fact{Values: vals})
		}
		leads := slices.ContainsFunc(vals, func(x int64) bool { return c.capture(x) >= 0 })
		if leads || !slices.Contains(vals, 0) {
			return c.Intern(lane.Fact{Values: vals, Leads: leads})
		}
	case *types.Signature:
		if cancelFunc(t) {
			break // the function that cancels a context
		}
		if zero {
			return c.Intern(lane.Fact{Null: true})
		}
		if fn, free := c.closureOf(vals); fn != nil {
			return c.Intern(lane.Fact{Values: vals, Closure: fn, Free: free})
		}
		if !slices.Contains(vals, 0) {
			return c.Intern(lane.Fact{Values: vals})
		}
	case *types.Slice, *types.Map, *types.Struct:
		if _, record := u.(*types.Struct); zero && !record {
			return c.Intern(lane.Fact{Null: true})
		}
		if !slices.Contains(vals, 0) && special(t) == "" {
			return c.Intern(lane.Fact{Values: vals})
		}
	}
	// The scan loses what the value refers to.
	lanes := make([]laneSet, len(vals))
	named := false
	for i, x := range vals {
		c.visiting(func(to, size int64) int64 {
			lanes[i] |= c.indexed.named(-1, to, size)
			return to
		}).value(t, x)
		named = named || lanes[i] != 0
	}
	own := named && c.alike(vals, func(i int) laneSet { return lanes[i] }) && !slices.Contains(lanes, c.indexed.all)
	return c.Intern(lane.Fact{Fixed: named && !own, Own: own})
}

// fixedWords reports whether every address is ordinary setup memory of n words. The
// contents of slots and Scratch slices belong to the state.
func (c *laneScan) fixedWords(vals []int64, n int64) bool {
	if len(vals) == 0 {
		return false
	}
	for _, addr := range vals {
		if addr <= 0 || addr+n > c.fixedEnd {
			return false
		}
		for at := addr; at < addr+n; at++ {
			if index, _ := c.indexed.column(at); index >= 0 || at < int64(len(c.scratchWords)) && c.scratchWords[at] != 0 {
				return false
			}
		}
	}
	return true
}

// relation tells what the elements at vals are to the scanned actors: their own
// lanes, the other lane of two, or neither.
type relation int

const (
	unrelated relation = iota
	ownLane
	otherLane
)

func (c *laneScan) relate(vals []int64, size int64) relation {
	l := c.indexed
	lane := func(addr int64) int {
		for _, col := range l.columns {
			if at := addr - col.base; size == col.size && at >= 0 && at < size*int64(l.n) && at%size == 0 {
				return int(at / size)
			}
		}
		return -1
	}
	all := func(want func(i, addr int64) bool) bool {
		for k, i := range c.members {
			if !want(int64(i), vals[k]) {
				return false
			}
		}
		return len(c.members) > 0
	}
	if all(func(i, addr int64) bool { return int64(lane(addr)) == i }) {
		return ownLane
	}
	if l.n == 2 && all(func(i, addr int64) bool { return int64(lane(addr)) == 1-i }) {
		return otherLane
	}
	// Each worker needs an element of its own in a Scratch slice, since no
	// step sees what another one left there.
	for _, r := range c.scratchRanges {
		if all(func(i, addr int64) bool {
			return addr >= r.base && addr+size <= r.base+r.size && addr-i*size == vals[0]-int64(c.members[0])*size
		}) {
			for k, i := range c.members {
				for at := vals[k]; at < vals[k]+size; at++ {
					if l.scratchOwn[at]>>i&1 == 0 {
						l.scratchOwn[at] |= 1 << i
						c.grew = true // names knows more
					}
				}
			}
			return ownLane
		}
	}
	return unrelated
}

// call analyzes a call of fn. An escaped function can be called by anyone, with
// unknown arguments.
func (c *laneScan) call(fn *ssa.Function, free, args []*lane.Fact, escaped bool) *laneCall {
	if c.wide[fn] {
		args = slices.Clone(args)
		for i, f := range args {
			if f.Values != nil && !f.Index && hasInfo(fn.Params[i].Type(), types.IsInteger) {
				args[i] = c.Intern(lane.Fact{Fixed: f.Fixed, Choice: f.Choice})
			}
		}
	}
	for len(free) < len(fn.FreeVars) {
		free = append(slices.Clip(free), c.Intern(c.typed(lane.Fact{}, fn.FreeVars[len(free)].Type())))
	}
	for len(args) < len(fn.Params) {
		args = append(slices.Clip(args), c.Intern(c.typed(lane.Fact{}, fn.Params[len(args)].Type())))
	}
	key := fmt.Sprintf("%d %p %v %v", c.id, fn, escaped, c.loose)
	for _, f := range slices.Concat(free, args) {
		key += fmt.Sprintf(" %p", f)
	}
	if !c.quiet {
		if r := c.done[key]; r != nil {
			return r
		}
		c.quiet = true
		r := c.call(fn, free, args, escaped)
		c.quiet = false
		c.done[key] = r
		if c.gaveUp {
			return r
		}
		return c.body(key, fn, free, args, escaped)
	}
	if r := c.guess[key]; r != nil {
		r.used = r.used || r.running
		return r
	}
	if c.contexts[fn]++; c.contexts[fn] > 50 && !c.wide[fn] {
		c.wide[fn], c.grew = true, true
	}
	r := &laneCall{running: true}
	if c.depth > 200 || len(c.guess) > scanLimit {
		c.giveUp()
	}
	if c.gaveUp {
		return &laneCall{parks: true, acts: true, fails: true, result: c.Clean}
	}
	c.guess[key] = r
	mark := len(c.order)
	for range 20 {
		next := c.body(key, fn, free, args, escaped)
		used := r.used
		if !used || next.parks == r.parks && next.acts == r.acts && next.fails == r.fails && next.result == r.result {
			c.guess[key] = next
			c.order = append(c.order, key)
			return next
		}
		// The calls below saw the wrong result of a recursive call.
		for _, k := range c.order[mark:] {
			delete(c.guess, k)
		}
		c.order = c.order[:mark]
		r = &laneCall{parks: next.parks, acts: next.acts, fails: next.fails, result: next.result, running: true}
		c.guess[key] = r
	}
	c.giveUp()
	return r
}

// laneBody is the analysis of one call.
type laneBody struct {
	*laneScan
	*laneCall
	key     string
	f       *function
	fn      *ssa.Function
	escaped bool
	env     map[ssa.Value]*lane.Fact
	stops   []int // positions in the code that can suspend the actor
	bodyVisits
}

func (c *laneScan) body(key string, fn *ssa.Function, free, args []*lane.Fact, escaped bool) *laneCall {
	c.depth++
	defer func() { c.depth-- }()
	b := &laneBody{
		laneScan: c, laneCall: &laneCall{},
		key: key, f: c.modelExecution.compiledFunction(fn), fn: fn, escaped: escaped, env: map[ssa.Value]*lane.Fact{},
		bodyVisits: bodyVisits{acting: map[ssa.Instruction]bool{}, failing: map[ssa.Instruction]bool{}},
	}
	for i, v := range fn.FreeVars {
		b.env[v] = free[i]
	}
	for i, v := range fn.Params {
		b.env[v] = args[i]
	}
	quiet := c.quiet
	c.quiet = true
	for i := 0; b.pass(); i++ {
		if i == 50 {
			c.giveUp()
			break
		}
	}
	c.quiet = quiet
	if !quiet {
		c.scanned[fn] = true
		b.pass()
		b.markOwn()
	}
	b.finish()
	return b.laneCall
}

// pass evaluates every instruction and reports whether a fact changed.
func (b *laneBody) pass() bool {
	b.laneCall.result, b.stops, b.deferred = nil, b.stops[:0], false
	b.loops = map[*flow.Loop]bool{}
	changed := false
	for pc, ins := range b.f.code {
		f := b.eval(pc, ins)
		if v, ok := ins.(ssa.Value); ok && f != nil && b.env[v] != f {
			b.env[v], changed = f, true
		}
		if b.gaveUp {
			return false
		}
	}
	b.parks = len(b.stops) > 0
	return changed
}

// markOwn records which registers hold the actor's own index.
func (b *laneBody) markOwn() {
	l := b.indexed
	if l.id == nil || b.members == nil {
		return
	}
	regs := b.own[b.f.fn]
	if regs == nil {
		regs = map[int]bool{}
		b.own[b.f.fn] = regs
	}
	for v, i := range b.f.slots {
		if !types.Identical(v.Type(), l.id) {
			continue
		}
		f := b.env[v]
		own := f != nil && f.Index && f.Values != nil
		for k, x := range b.members {
			own = own && f.Values[k] == l.idBase+int64(x)
		}
		was, seen := regs[i]
		regs[i] = own && (was || !seen)
	}
}

// value returns the fact of an operand.
func (b *laneBody) value(x ssa.Value) *lane.Fact {
	switch x := x.(type) {
	case *ssa.Const:
		switch t := x.Type().Underlying().(type) {
		case *types.Basic:
			if t.Info()&types.IsInteger != 0 && x.Value != nil {
				return b.number(b.constant(x))
			}
		case *types.Pointer, *types.Signature, *types.Map, *types.Chan, *types.Interface:
			return b.Intern(lane.Fact{Null: true})
		case *types.Slice:
			return b.Intern(lane.Fact{Null: true, Empty: true})
		case *types.Struct:
			return b.Structured(b.zero(nil, t, 0))
		}
	case *ssa.Function:
		return b.Intern(lane.Fact{Closure: b.resolveFunction(x)})
	case *ssa.Global:
		if b.mutable(x) {
			return b.known(slices.Repeat([]int64{b.receivers[x]}, b.width()), x.Type())
		}
	default:
		if f := b.env[x]; f != nil {
			return f
		}
	}
	return b.Clean
}

// zero appends the nil pointers in the zero value of a struct at a position.
func (b *laneBody) zero(parts []lane.Part, t *types.Struct, at int64) []lane.Part {
	for i := range t.NumFields() {
		next := at + offset(t, i)
		switch f := t.Field(i).Type().Underlying().(type) {
		case *types.Pointer:
			parts = append(parts, lane.Part{At: next, Fact: b.Intern(lane.Fact{Null: true})})
		case *types.Struct:
			parts = b.zero(parts, f, next)
		}
	}
	return parts
}

func (c *laneScan) mutable(g *ssa.Global) bool {
	addr := c.receivers[g]
	return addr != 0 && !c.receiverWords[addr]
}

const (
	storedIndex = "the actor index is stored where the check does not follow it"
	passedIndex = "the actor index is passed to a call that the check does not follow"
)

// eval returns what an instruction computes and records what it does. Every
// case follows the index or refuses it.
func (b *laneBody) eval(pc int, ins ssa.Instruction) *lane.Fact {
	f := b.Clean
	if _, call := ins.(ssa.CallInstruction); !call && b.suspends(ins, nil) {
		b.stops = append(b.stops, pc)
	}
	switch x := ins.(type) {
	case *ssa.Alloc:
		f = b.Intern(lane.Fact{Object: b.object(x)})
	case *ssa.MakeSlice:
		b.reject(ins, x.Len, x.Cap)
		f = b.Intern(lane.Fact{Object: b.object(x)})
	case *ssa.MakeClosure:
		free := make([]*lane.Fact, len(x.Bindings))
		for i, v := range x.Bindings {
			free[i] = b.value(v)
		}
		f = b.Intern(lane.Fact{Closure: x.Fn.(*ssa.Function), Free: free})
	case *ssa.Phi:
		f = b.phi(x)
	case *ssa.UnOp:
		if x.Op == token.MUL {
			f = b.loadFrom(x)
		}
		if x.Op != token.MUL {
			b.reject(ins, x.X)
		}
	case *ssa.Store:
		b.store(x, b.value(x.Addr), b.value(x.Val))
	case *ssa.FieldAddr:
		f = b.fieldAddr(x)
	case *ssa.Field:
		f = b.field(x)
	case *ssa.IndexAddr:
		f = b.indexAddr(x)
	case *ssa.Slice:
		f = b.slice(x)
	case *ssa.BinOp:
		f = b.binOp(x)
	case *ssa.Convert:
		if f = b.value(x.X); !hasInfo(x.X.Type(), types.IsInteger) || !hasInfo(x.Type(), types.IsInteger) {
			b.reject(ins, x.X)
			f = b.Clean
		} else if f.Values != nil {
			next := *f
			next.Values = make([]int64, len(f.Values))
			for i, n := range f.Values {
				next.Values[i] = narrow(n, x.Type())
			}
			f = b.Intern(next)
		}
	case *ssa.ChangeType:
		f = b.value(x.X)
	case *ssa.Extract:
		if p := b.value(x.Tuple).Part(int64(x.Index)); p != nil {
			f = p
		}
	case *ssa.Return:
		b.returns(x)
	case ssa.CallInstruction:
		f = b.callOf(pc, x)
	case *ssa.RunDefers:
		if b.deferred {
			b.stops = append(b.stops, pc)
		}
	case *ssa.Send:
		b.leave(ins, storedIndex, x.X)
	case *ssa.Select:
		for _, s := range x.States {
			if s.Send != nil {
				b.leave(ins, storedIndex, s.Send)
			}
		}
	case *ssa.MakeInterface:
		if f = b.value(x.X); f.Index && b.reports(x) {
			f = b.Clean
		} else if f.HoldsIndex() {
			b.refuse(ins, "the actor index is converted to an interface")
			f = b.Clean
		}
		f = b.Intern(lane.Fact{Object: f.Object, Offset: f.Offset, Closure: f.Closure, Free: f.Free, Parts: f.Parts})
	case *ssa.Panic:
		b.reject(ins, x.X)
		if b.image.recovers && b.value(x.X).Traced() {
			b.leave(ins, storedIndex, x.X)
		}
	case *ssa.If, *ssa.Jump, *ssa.Range, *ssa.Next, *ssa.MakeMap, *ssa.MakeChan:
		b.reject(ins, operandsOf(ins)...)
	case *ssa.TypeAssert:
		// The value can be used through its new type unseen.
		if b.value(x.X).Traced() {
			b.leave(ins, storedIndex, x.X)
		}
	case *ssa.MapUpdate:
		b.subscript(ins, x.Map, x.Key)
		b.leave(ins, storedIndex, x.Key, x.Value)
	case *ssa.Index:
		b.reject(ins, x.X)
		if b.value(x.X).Traced() {
			b.leave(ins, storedIndex, x.X)
		}
		b.subscript(ins, x.X, x.Index)
	case *ssa.Lookup:
		b.subscript(ins, x.X, x.Index)
	case *flow.OperandCheck:
		// Both values come from one expression, so every worker gets the
		// same answer.
	default:
		b.leave(ins, "the actor index flows into "+flow.KindName(ins)+", which the check does not follow", operandsOf(ins)...)
	}
	return b.visit(ins, f)
}

// reports reports whether a value goes nowhere but into the message of a
// failure, which ends the run. The failures of two workers can then differ in
// that text alone, and any of them is a correct report.
func (b *laneBody) reports(v ssa.Value) bool {
	call := func(use ssa.Instruction) bool {
		x, ok := use.(*ssa.Call)
		if !ok {
			return false
		}
		op := intrinsicOf(x.Call.StaticCallee())
		switch op.String() {
		case "fmt.Sprint", "fmt.Sprintf", "fmt.Sprintln", "fmt.Errorf", "errors.New":
			return b.pure(intrinsics["fmt.Sprintf"]) && b.reports(x)
		default:
			return op.has(asserts)
		}
	}
	return !slices.ContainsFunc(flow.Uses(v), func(use ssa.Instruction) bool {
		switch use := use.(type) {
		case *ssa.Panic:
			if !b.quiet {
				b.told = position(use)
			}
			return false
		case *ssa.MakeInterface:
			return !b.reports(use)
		case *ssa.ChangeInterface:
			return !b.reports(use)
		case *ssa.Store:
			// An element of the operands of a call.
			at, ok := use.Addr.(*ssa.IndexAddr)
			if !ok {
				return true
			}
			args, ok := at.X.(*ssa.Alloc)
			return !ok || slices.ContainsFunc(flow.Uses(args), func(ins ssa.Instruction) bool {
				if at, ok := ins.(*ssa.IndexAddr); ok {
					return slices.ContainsFunc(flow.Uses(at), func(ref ssa.Instruction) bool { return !lane.OnlyStores(ref, at) })
				}
				list, ok := ins.(*ssa.Slice)
				return !ok || slices.ContainsFunc(flow.Uses(list), func(ins ssa.Instruction) bool { return !call(ins) })
			})
		}
		return !call(use)
	})
}

func operandsOf(ins ssa.Instruction) []ssa.Value {
	var out []ssa.Value
	for _, op := range ins.Operands(nil) {
		if *op != nil {
			out = append(out, *op)
		}
	}
	return out
}

// reject refuses an instruction that uses an index in some other way.
func (b *laneBody) reject(ins ssa.Instruction, xs ...ssa.Value) {
	for _, x := range xs {
		if x != nil && b.value(x).HoldsIndex() {
			b.refuse(ins, "the actor index flows into "+flow.KindName(ins)+", which the check does not follow")
		}
	}
}

// subscript refuses an index that selects an element of coll.
func (b *laneBody) subscript(ins ssa.Instruction, coll, index ssa.Value) {
	if b.value(index).HoldsIndex() {
		b.refuse(ins, nameOf(coll)+" indexed by the actor is not declared with Lanes or Scratch")
	}
}

// nameOf returns the name of the variable or field that x comes from.
func nameOf(x ssa.Value) string {
	if load, ok := x.(*ssa.UnOp); ok && load.Op == token.MUL {
		x = load.X
	}
	switch x := x.(type) {
	case *ssa.FreeVar, *ssa.Global, *ssa.Parameter:
		return x.Name()
	case *ssa.Alloc:
		if x.Comment != "" {
			return x.Comment
		}
	case *ssa.FieldAddr:
		return pointed(x).Name()
	}
	return "storage"
}

// pointed returns the struct field that x points to.
func pointed(x *ssa.FieldAddr) *types.Var {
	return x.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct).Field(x.Field)
}

// leave handles values that go where the scan does not follow them.
func (b *laneBody) leave(ins ssa.Instruction, why string, xs ...ssa.Value) {
	for _, x := range xs {
		b.escape(b.value(x), ins, why)
	}
}

func (c *laneScan) escape(f *lane.Fact, ins ssa.Instruction, why string) {
	if c.quiet {
		return
	}
	if f.HoldsIndex() {
		c.refuse(ins, why)
	}
	c.outlives(f, ins)
	if o := f.Object; o != nil && !o.Escaped {
		o.Escaped, c.grew = true, true
		for _, cell := range o.Cells {
			c.escape(cell, ins, why)
		}
	}
	for _, p := range f.Parts {
		c.escape(p.Fact, ins, why)
	}
	if f.Closure != nil && len(f.Closure.Blocks) > 0 && intrinsicOf(f.Closure) == nil {
		c.holdIndex(f)
		was := c.loose
		c.loose = true
		c.call(f.Closure, f.Free, nil, true)
		c.loose = was
	}
}

// holdIndex records which numbers the closures that a value leads to captured, if
// they come from the actor's index.
func (c *laneScan) holdIndex(f *lane.Fact) {
	seen := map[*lane.Object]bool{}
	var walk func(f *lane.Fact)
	walk = func(f *lane.Fact) {
		if o := f.Object; o != nil && !seen[o] {
			seen[o] = true
			for _, cell := range o.Cells {
				walk(cell)
			}
		}
		for _, p := range f.Parts {
			walk(p.Fact)
		}
		for j, g := range f.Free {
			c.assign(c.indexed.captured, f.Closure, j, f.Closure.FreeVars[j].Type(), g, true)
			walk(g)
		}
	}
	walk(f)
}

// assign adds what the code knows of a register or a captured value to its role.
// The index of a worker matters only if other actors can run the code.
func (c *laneScan) assign(roles map[*ssa.Function]map[int]*laneRole, fn *ssa.Function, i int, t types.Type, f *lane.Fact, loose bool) {
	next := laneRole{choice: c.Named(f)}
	if loose {
		next.words, next.unknown = c.indexWords(f, t)
	}
	next.numbers = c.indexNumbers(f, t)
	if !next.choice && !next.unknown && len(next.words)+len(next.numbers) == 0 {
		return
	}
	if roles[fn] == nil {
		roles[fn] = map[int]*laneRole{}
	}
	r := roles[fn][i]
	if r == nil {
		r = &laneRole{}
		roles[fn][i] = r
	}
	for _, w := range next.numbers {
		k := slices.IndexFunc(r.numbers, func(old indexNumber) bool { return slices.Equal(old.path, w.path) })
		if k < 0 {
			r.numbers = append(r.numbers, w)
			continue
		}
		for n, set := range w.lanes {
			r.numbers[k].lanes[n] |= set
		}
	}
	r.choice, r.unknown = r.choice || next.choice, r.unknown || next.unknown
	for _, w := range next.words {
		k := slices.IndexFunc(r.words, func(old indexWord) bool { return old.in == w.in && old.at == w.at })
		if k < 0 {
			r.words = append(r.words, w)
			continue
		}
		for n, set := range w.lanes {
			r.words[k].lanes[n] |= set
		}
	}
}

// indexNumbers returns the numbers computed from the index of a worker that a
// value of type t leads to. It leaves out those that it cannot locate, and
// those of a closure, which have a role of their own. laneChecker then takes
// two states for different, which only costs time.
func (c *laneScan) indexNumbers(f *lane.Fact, t types.Type) (out []indexNumber) {
	seen := map[*lane.Object]bool{}
	left := 1000 // objects that refer to each other can have many paths
	var walk func(f *lane.Fact, path []indexStep, packed bool)
	walk = func(f *lane.Fact, path []indexStep, packed bool) {
		if left--; left < 0 {
			return
		}
		if f.Index && len(f.Values) == len(c.members) {
			w := indexNumber{slices.Clone(path), map[int64]laneSet{}}
			for k, n := range f.Values {
				w.lanes[n] |= 1 << c.members[k]
			}
			out = append(out, w)
			return
		}
		if o := f.Object; o != nil && f.Offset >= 0 && !seen[o] {
			seen[o] = true
			for off, cell := range o.Cells {
				if off >= 0 {
					walk(cell, append(path, indexStep{behind, off - f.Offset}), false)
				}
			}
			seen[o] = false
		}
		for _, p := range f.Parts {
			switch at := slices.Clone(path); {
			case packed:
				walk(p.Fact, append(at, indexStep{inStruct, p.At}), false)
			case len(at) > 0: // memory holds the words of a struct one by one
				at[len(at)-1].at += p.At
				walk(p.Fact, at, false)
			default:
				walk(p.Fact, nil, false)
			}
		}
	}
	_, tuple := t.(*types.Tuple)
	walk(f, nil, tuple || width(t) > 1)
	return out
}

// indexWords returns the words that hold a number that comes from the index of a
// worker, for a value of type t. It reports true if there may be others.
func (c *laneScan) indexWords(f *lane.Fact, t types.Type) (words []indexWord, unknown bool) {
	add := func(in indexPlace, at int64, f *lane.Fact) {
		switch {
		case f.Index && len(f.Values) == len(c.members):
			w := indexWord{in, at, map[int64]laneSet{}}
			for k, n := range f.Values {
				w.lanes[n] |= 1 << c.members[k]
			}
			words = append(words, w)
		case f.HoldsIndex():
			unknown = true
		}
	}
	switch {
	case f.Leads:
		w := indexWord{behind, 0, map[int64]laneSet{}}
		for _, addr := range f.Values {
			lane := c.capture(addr)
			if lane < 0 {
				return nil, true
			}
			w.lanes[c.load(addr)] |= 1 << lane
		}
		return []indexWord{w}, false
	case f.Object != nil:
		for off, cell := range f.Object.Cells {
			if off < 0 || f.Offset < 0 {
				unknown = unknown || cell.HoldsIndex()
			} else {
				add(behind, off-f.Offset, cell)
			}
		}
	case len(f.Parts) > 0:
		in := inStruct
		if _, tuple := t.(*types.Tuple); !tuple && width(t) == 1 {
			in = inValue
		}
		for _, p := range f.Parts {
			add(in, p.At, p.Fact)
		}
	default:
		add(inValue, 0, f)
	}
	return words, unknown
}

type scannedObject struct {
	object *lane.Object
	group  laneGroup
}

type laneAllocation struct {
	site  ssa.Value
	owner string
	group int
}

// object returns what stands for the memory that an instruction allocates.
func (b *laneBody) object(x ssa.Value) *lane.Object {
	key := laneAllocation{site: x, owner: b.key}
	if b.wide[b.fn] {
		key.owner, key.group = "", b.id
	}
	o := b.objects[key]
	if o == nil {
		o = lane.NewObject(x, key.owner)
		b.objects[key] = o
		b.allocations = append(b.allocations, scannedObject{o, b.laneGroup})
	}
	return o
}

// read returns what n words of an object hold. A pointer or a closure that the
// scan can no longer tell from others escapes, since anything can use it then.
func (b *laneBody) read(ins ssa.Instruction, o *lane.Object, at, n int64) *lane.Fact {
	f := b.Load(o, at, n)
	for off, cell := range o.Cells {
		to := f
		if n > 1 {
			if to = b.Clean; at >= 0 && off >= 0 {
				to = cell
			}
		}
		if (at < 0 || off < 0 || off >= at && off < at+n) && lane.Lost(cell, to) {
			b.escape(cell, ins, lane.MixedIndex)
		}
	}
	return f
}

func (b *laneBody) phi(x *ssa.Phi) *lane.Fact {
	var f *lane.Fact
	for _, edge := range x.Edges {
		if _, fixed := edge.(*ssa.Const); !fixed && b.env[edge] == nil {
			if _, ok := b.f.slots[edge]; ok {
				continue // not evaluated yet
			}
		}
		next, ok := b.Join(f, b.value(edge))
		if !ok {
			b.refuse(x, lane.MixedIndex)
		}
		for _, was := range []*lane.Fact{f, b.value(edge)} {
			if lane.Lost(was, next) {
				b.escape(was, x, lane.MixedIndex)
			}
		}
		f = next
	}
	return f
}

// loadFrom reads memory.
func (b *laneBody) loadFrom(x *ssa.UnOp) *lane.Fact {
	ptr := b.value(x.X)
	t, n := x.Type(), width(x.Type())
	switch {
	case ptr.Object != nil:
		return b.orZero(b.read(x, ptr.Object, ptr.Offset, n), ptr, t)
	case ptr.Leads:
		vals := make([]int64, len(ptr.Values))
		for i, addr := range ptr.Values {
			vals[i] = b.load(addr)
			if b.members == nil || b.capture(addr) != b.members[i] {
				b.refuse(x, "the index of another actor is read")
				return b.Clean
			}
		}
		return b.Intern(lane.Fact{Values: vals, Index: true})
	case b.fixedWords(ptr.Values, n) && !b.changes(ptr.Values, n):
		vals := make([]int64, len(ptr.Values))
		for i, addr := range ptr.Values {
			if n == 1 {
				vals[i] = b.load(addr)
				continue
			}
			words := make([]int64, n)
			for j := range words {
				words[j] = b.load(addr + int64(j))
			}
			vals[i] = b.pack(words...)
		}
		return b.known(vals, t)
	case ptr.Values == nil:
		b.readsTarget(x, b.target(x.X))
	}
	return b.Clean
}

// orZero returns what a load of type t through ptr gives, if f tells what code
// stored there. Some of the words can still be zero.
func (b *laneBody) orZero(f, ptr *lane.Fact, t types.Type) *lane.Fact {
	n := width(t)
	var parts []lane.Part
	leaves(t, 0, func(at int64, t types.Type) {
		p := f
		if n > 1 {
			if p = f.Part(at); p == nil {
				return
			}
		}
		// A nil pointer, map or function needs no look, see join.
		_, list := t.Underlying().(*types.Slice)
		zero := b.Intern(lane.Fact{Null: true, Empty: list})
		if _, basic := t.Underlying().(*types.Basic); basic {
			zero = b.number(0)
		}
		if !p.HoldsIndex() && ptr.Object.Unset(ptr.Offset, at) {
			p, _ = b.Join(p, zero)
		}
		parts = append(parts, lane.Part{At: at, Fact: p})
	})
	if len(parts) == 0 {
		return b.Clean // an empty struct or array
	}
	if n == 1 {
		return parts[0].Fact
	}
	return b.WithPosition(b.Structured(parts), f)
}

func (b *laneBody) store(x *ssa.Store, ptr, f *lane.Fact) {
	t := x.Val.Type()
	b.writes(x, ptr, width(t), b.target(x.Addr))
	if o := ptr.Object; o != nil {
		if !b.quiet {
			o.Store(ptr.Offset, b.split(f, t), x)
		}
		if !o.Escaped {
			return
		}
	}
	b.leave(x, storedIndex, x.Val)
}

func (b *laneBody) fieldAddr(x *ssa.FieldAddr) *lane.Fact {
	ptr := b.value(x.X)
	at := offset(x.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct), x.Field)
	switch {
	case ptr.Null:
		return ptr // using it panics
	case ptr.Object != nil:
		if ptr.Offset < 0 {
			at = -1
		} else {
			at += ptr.Offset
		}
		return b.Intern(lane.Fact{Object: ptr.Object, Offset: at})
	case ptr.Values != nil:
		return b.addresses(ptr.Values, at)
	}
	return b.Clean
}

// addresses returns the fact for pointers that lie at words after vals.
func (b *laneBody) addresses(vals []int64, at int64) *lane.Fact {
	vals = slices.Clone(vals)
	leads := false
	for i := range vals {
		vals[i] += at
		leads = leads || b.capture(vals[i]) >= 0
	}
	return b.Intern(lane.Fact{Values: vals, Leads: leads})
}

func (b *laneBody) field(x *ssa.Field) *lane.Fact {
	f := b.value(x.X)
	at := offset(x.X.Type().Underlying().(*types.Struct), x.Field)
	n := width(x.Type())
	if width(x.X.Type()) == 1 && n == 1 && len(f.Parts) == 0 {
		return f // the same word
	}
	if f.Values != nil {
		vals := make([]int64, len(f.Values))
		for i, id := range f.Values {
			if vals[i] = id; width(x.X.Type()) > 1 {
				if words := b.values[id][at : at+n]; n == 1 {
					vals[i] = words[0]
				} else {
					vals[i] = b.pack(words...)
				}
			}
		}
		return b.known(vals, x.Type())
	}
	if n == 1 {
		if p := f.Part(at); p != nil {
			return p
		}
		return b.Clean
	}
	var parts []lane.Part
	for _, p := range f.Parts {
		if p.At >= at && p.At < at+n {
			parts = append(parts, lane.Part{At: p.At - at, Fact: p.Fact})
		}
	}
	return b.Structured(parts)
}

// elements returns the address of the first element and the length of a slice or
// of the array that x points to, if setup fixed them.
func (b *laneBody) elements(x ssa.Value) (base, n []int64) {
	f := b.value(x)
	if f.Values == nil {
		return nil, nil
	}
	switch t := x.Type().Underlying().(type) {
	case *types.Slice:
		for _, id := range f.Values {
			base, n = append(base, b.values[id][0]), append(n, b.values[id][1])
		}
	case *types.Pointer:
		if a, ok := t.Elem().Underlying().(*types.Array); ok {
			base, n = f.Values, slices.Repeat([]int64{a.Len()}, len(f.Values))
		}
	}
	return base, n
}

func (b *laneBody) indexAddr(x *ssa.IndexAddr) *lane.Fact {
	coll, index := b.value(x.X), b.value(x.Index)
	size := width(x.Type().Underlying().(*types.Pointer).Elem())
	base, n := b.elements(x.X)
	var addrs []int64
	if base != nil && index.Values != nil {
		for i, at := range index.Values {
			if at < 0 || at >= n[i] {
				addrs = nil
				break
			}
			addrs = append(addrs, base[i]+at*size)
		}
	}
	switch {
	case coll.Null:
		return b.Intern(lane.Fact{Null: true}) // using it panics
	case index.HoldsIndex():
		if addrs == nil || b.relate(addrs, size) == unrelated {
			if addrs != nil && b.namesLanes(addrs) {
				b.refuse(x, "the actor index selects an element of "+nameOf(x.X)+" other than the actor's own lane")
			} else {
				b.subscript(x, x.X, x.Index)
			}
			return b.Clean
		}
		return b.addresses(addrs, 0)
	case coll.Object != nil:
		at := int64(-1)
		if coll.Offset >= 0 && index.Values != nil {
			at = coll.Offset + index.Values[0]*size
		}
		return b.Intern(lane.Fact{Object: coll.Object, Offset: at})
	case addrs != nil:
		return b.addresses(addrs, 0)
	}
	return b.Clean
}

// namesLanes reports whether an address lies in the slots.
func (c *laneScan) namesLanes(addrs []int64) bool {
	return slices.ContainsFunc(addrs, func(at int64) bool { i, _ := c.indexed.column(at); return i >= 0 })
}

func (b *laneBody) slice(x *ssa.Slice) *lane.Fact {
	coll := b.value(x.X)
	base, n := b.elements(x.X)
	b.indexed.reslices = b.indexed.reslices || b.extends(x)
	index := false
	bounds := [3][]int64{}
	known := base != nil
	for i, v := range []ssa.Value{x.Low, x.High, x.Max} {
		if v == nil {
			continue
		}
		f := b.value(v)
		index = index || f.HoldsIndex()
		bounds[i] = f.Values
		known = known && f.Values != nil
	}
	_, text := x.X.Type().Underlying().(*types.Basic)
	if text || !known {
		if index {
			b.refuse(x, "the actor index is sliced")
		}
		if coll.Object != nil {
			at := coll.Offset
			if x.Low != nil {
				at = -1
			}
			return b.Intern(lane.Fact{Object: coll.Object, Offset: at})
		}
		return b.Clean
	}
	elem := x.Type().Underlying().(*types.Slice).Elem()
	size := width(elem)
	heads := make([]int64, len(base))
	lanes := make([]int64, len(base))
	single := true
	for i := range base {
		limit := n[i]
		if _, ok := x.X.Type().Underlying().(*types.Slice); ok {
			limit = b.values[coll.Values[i]][2]
		}
		low, high, most := int64(0), n[i], limit
		if bounds[0] != nil {
			low = bounds[0][i]
		}
		if bounds[1] != nil {
			high = bounds[1][i]
		}
		if bounds[2] != nil {
			most = bounds[2][i]
		}
		if low < 0 || low > high || high > most || most > limit {
			high, low, single = 0, 0, false
		}
		single = single && high == low+1 && most == high
		lanes[i] = base[i] + low*size
		heads[i] = b.pack(lanes[i], high-low, most-low)
	}
	if index && (!single || b.relate(lanes, size) == unrelated) {
		b.refuse(x, "the actor index is sliced with other elements, take one lane with s[i:i+1:i+1]")
		return b.Clean
	}
	return b.Intern(lane.Fact{Values: heads})
}

// extends reports whether code can take more elements than a slice from setup
// has, up to its capacity.
func (b *laneBody) extends(x *ssa.Slice) bool {
	_, list := x.X.Type().Underlying().(*types.Slice)
	coll := b.value(x.X)
	if !list || x.High == nil || coll.Null || coll.Object != nil {
		return false
	}
	_, n := b.elements(x.X)
	high := b.value(x.High).Values
	for i := range high {
		if high[i] > 0 && (n == nil || high[i] > n[i]) {
			return true
		}
	}
	return high == nil
}

func (b *laneBody) binOp(x *ssa.BinOp) *lane.Fact {
	l, r := b.value(x.X), b.value(x.Y)
	index := l.HoldsIndex() || r.HoldsIndex()
	if comparison(x.Op) {
		if others := b.others(x); others != nil {
			b.loops[others.Loop], b.reads = true, b.reads || !b.quiet
		} else if pair := b.pair(x); pair != nil {
			for _, l := range pair {
				b.loops[l.Loop], b.reads = true, b.reads || !b.quiet
			}
		} else if index && !b.agree(x, l, r) {
			b.refuse(x, "the actor index is compared with a value, which can tell the workers apart")
		}
		b.compareLanes(x)
		return b.Clean
	}
	if l.Values != nil && r.Values != nil && (!index || len(b.members) > 1 || b.indexed.n == 1) {
		if vals, ok := calculate(x.Op, l.Values, r.Values, x.Type()); ok {
			return b.Intern(lane.Fact{Values: vals, Index: index})
		}
	}
	if index {
		b.refuse(x, "the actor index takes part in arithmetic that the check does not follow")
	}
	return b.Clean
}

// agree reports whether a comparison gives every worker the same result, as a
// check of the index against the number of lanes does.
func (b *laneBody) agree(ins *ssa.BinOp, l, r *lane.Fact) bool {
	if l.Values == nil || r.Values == nil || len(b.members) < 2 && b.indexed.n > 1 {
		return false
	}
	t := ins.X.Type()
	var first bool
	for i, x := range l.Values {
		y := r.Values[i]
		var same bool
		switch ins.Op {
		case token.EQL:
			same = x == y
		case token.NEQ:
			same = x != y
		case token.LSS:
			same = b.less(t, x, y)
		case token.LEQ:
			same = !b.less(t, y, x)
		case token.GTR:
			same = b.less(t, y, x)
		case token.GEQ:
			same = !b.less(t, x, y)
		}
		if i > 0 && same != first {
			return false
		}
		first = same
	}
	return true
}

// compareLanes refuses to compare the address of the own lane, or of the other
// one of two, with that of a lane at a fixed position. That is a comparison of
// their indices.
func (b *laneBody) compareLanes(x *ssa.BinOp) {
	for _, v := range [][2]ssa.Value{{x.X, x.Y}, {x.Y, x.X}} {
		if b.ownPointer(v[0]) && (b.placed(v[1]) || b.value(v[1]).Fixed) {
			b.refuse(x, "the actor's lane is compared with one at a fixed position")
		}
	}
}

func (b *laneBody) returns(x *ssa.Return) {
	var f *lane.Fact
	if len(x.Results) == 1 {
		f = b.value(x.Results[0])
	} else {
		var parts []lane.Part
		for i, v := range x.Results {
			parts = append(parts, lane.Part{At: int64(i), Fact: b.value(v)})
		}
		f = b.Structured(parts)
	}
	if b.escaped {
		b.leave(x, "a closure returns the actor index where the check does not follow it", x.Results...)
	}
	old := b.laneCall.result
	next, ok := b.Join(old, f)
	if !ok {
		b.refuse(x, lane.MixedIndex)
	}
	for _, was := range []*lane.Fact{old, f} {
		if lane.Lost(was, next) {
			b.escape(was, x, lane.MixedIndex)
		}
	}
	b.laneCall.result = next
}

// callee resolves the function that a call runs and what it captured, or
// returns nil.
func (b *laneBody) callee(com *ssa.CallCommon) (*ssa.Function, []*lane.Fact) {
	if com.IsInvoke() {
		return nil, nil
	}
	f := b.value(com.Value)
	if fn := com.StaticCallee(); fn != nil {
		return b.resolveFunction(fn), f.Free
	}
	return f.Closure, f.Free
}

func (b *laneBody) callOf(pc int, ins ssa.CallInstruction) *lane.Fact {
	com := ins.Common()
	stop := func() {
		b.stops = append(b.stops, pc)
		if _, ok := ins.(*ssa.Defer); ok {
			b.deferred = true
		}
	}
	fn, free := b.callee(com)
	op := intrinsicOf(fn)
	if fn == nil || cancelFunc(com.Value.Type()) {
		op = operationOf(com)
	}
	if b.suspends(ins, op) {
		stop()
	}
	if fn, ok := com.Value.(*ssa.Builtin); ok {
		return b.builtin(ins, fn.Name(), com.Args)
	}
	switch {
	case op != nil:
		if b.yields[fn] {
			stop()
		}
		return b.modeled(ins, op, com.Args)
	case fn == nil && b.value(com.Value).Null && !com.IsInvoke():
		return b.Clean // it panics
	case fn == nil || len(fn.Blocks) == 0:
		stop()
		b.leave(ins, passedIndex, append(slices.Clip(com.Args), com.Value)...)
		b.anyCall(com)
		return b.Clean
	}
	args := make([]*lane.Fact, len(com.Args))
	for i, v := range com.Args {
		args[i] = b.value(v)
	}
	if _, ok := ins.(*ssa.Defer); ok && b.loose {
		b.reject(ins, com.Args...) // no register shows where a saved argument comes from
	}
	r := b.call(fn, free, args, false)
	if r.parks || b.yields[fn] {
		stop()
	}
	b.acting[ins], b.failing[ins] = r.acts, r.fails
	if r.result == nil {
		return b.Clean
	}
	return r.result
}

// anyCall scans whatever a call can run that the scan cannot resolve. The
// closures that code stores or that setup left behind are scanned elsewhere.
func (b *laneBody) anyCall(com *ssa.CallCommon) {
	if b.quiet {
		return
	}
	if !com.IsInvoke() {
		b.anyFunction(com.Value.Type())
		return
	}
	iface := com.Value.Type().Underlying().(*types.Interface)
	for _, d := range b.tables {
		if fn := d.methods[com.Method.Id()]; fn != nil && len(fn.Blocks) > 0 && intrinsicOf(fn) == nil && types.Implements(d.typ, iface) {
			b.call(fn, nil, nil, true)
		}
	}
}

// anyFunction records a call of a function of type t that the scan does not know.
func (b *laneBody) anyFunction(t types.Type) {
	if b.quiet {
		return
	}
	if t = t.Underlying(); !slices.ContainsFunc(b.unknown, func(old types.Type) bool { return types.Identical(t, old) }) {
		b.unknown, b.grew = append(b.unknown, t), true
	}
	if b.check {
		b.visits(position(b.fn.Blocks[0].Instrs[0]))
	}
	b.unresolved = b.unresolved || b.worker() && !b.check
}

// runsCode scans the code of the program that a modeled call runs. It refuses a
// kind of code that it does not know.
func (b *laneBody) runsCode(ins ssa.Instruction, op *intrinsic, args []ssa.Value) {
	switch op.code {
	case noCode:
	case startedCode:
		// The scan saw the call that got the function, or setup made it.
	case argumentCode:
		// The caller lets a known function escape, which scans it.
		for _, x := range args {
			if _, ok := x.Type().Underlying().(*types.Signature); ok && b.value(x).Closure == nil && !b.value(x).Null {
				b.anyFunction(x.Type())
			}
		}
	case methodCode:
		b.errorMethods()
	case lockerCode:
		b.lockerMethods(b.value(args[0]))
	case factoryCode:
		if fn := b.pools[args[0].(*ssa.Global)]; fn != nil {
			b.call(fn, nil, nil, true) // the result goes where the scan does not follow it
		}
	default:
		b.refuse(ins, "the check does not follow the code that "+op.name+" runs")
	}
}

// errorMethods scans the methods that the copies of the errors and fmt functions
// in errorModels call. What the copies do themselves shows in the entries of
// the operations.
func (b *laneBody) errorMethods() {
	if b.quiet {
		return
	}
	for _, d := range b.tables {
		if !types.Implements(d.typ, errorType.Underlying().(*types.Interface)) {
			continue
		}
		for _, name := range []string{"Error", "Is", "As", "Unwrap"} {
			if fn := d.methods[name]; fn != nil && len(fn.Blocks) > 0 && intrinsicOf(fn) == nil {
				b.call(fn, nil, nil, true)
			}
		}
	}
}

// lockerMethods scans the methods of the Locker that Cond.Wait calls. A
// *sync.Mutex has no code of its own.
func (b *laneBody) lockerMethods(cond *lane.Fact) {
	if b.condWait == nil {
		return // no value in the program is another Locker
	}
	if typ, held, ok := b.lockers(cond); !ok {
		b.call(b.condWait, nil, []*lane.Fact{cond}, false)
	} else if typ != nil {
		for _, name := range []string{"Unlock", "Lock"} {
			b.call(typ.methods[name], nil, []*lane.Fact{b.known(held, typ.typ)}, false)
		}
	}
}

// lockers returns the type and the values of the Locker in the Cond of each actor,
// or no type for a *sync.Mutex. It reports false if setup did not fix them or
// if they have several types.
func (b *laneBody) lockers(cond *lane.Fact) (typ *dispatch, held []int64, ok bool) {
	var words []int64
	for _, addr := range cond.Values {
		words = append(words, addr+condLocker)
	}
	if !b.fixedWords(words, 1) || b.changes(words, 1) {
		return nil, nil, false
	}
	for i, addr := range words {
		var d *dispatch
		if x := b.load(addr); kindOf(x) == wordBox {
			box := b.values[-stackBase-x]
			d, held = &b.tables[box[0]-1], append(held, box[1])
		}
		if i > 0 && d != typ || d != nil && (d.methods["Lock"] == nil || d.methods["Unlock"] == nil) {
			return nil, nil, false
		}
		typ = d
	}
	return typ, held, true
}

func (b *laneBody) builtin(ins ssa.Instruction, name string, args []ssa.Value) *lane.Fact {
	switch name {
	case "len", "cap":
		if _, n := b.elements(args[0]); n != nil && name == "len" && same(n) {
			return b.number(n[0])
		}
	case "append":
		b.fills(ins, args[0], true)
		f, call := b.value(args[0]), ins.(*ssa.Call)
		if f.Null || f.Values != nil && !slices.ContainsFunc(f.Values, func(id int64) bool { return b.values[id][2] > 0 }) {
			f = b.Intern(lane.Fact{Object: b.object(call)}) // it cannot use the array of the first operand
		}
		if f.Object == nil || f.Object.Escaped {
			b.escape(b.copied(ins, args[1]), ins, storedIndex)
			b.leave(ins, storedIndex, args[0])
			return b.Clean
		}
		if !b.quiet {
			f.Object.Store(-1, b.copied(ins, args[1]), ins)
		}
		return b.Intern(lane.Fact{Object: f.Object, Offset: -1})
	case "copy", "clear":
		b.fills(ins, args[0], false)
		if name == "clear" {
			break
		}
		if o := b.value(args[0]).Object; o != nil && !o.Escaped {
			if !b.quiet {
				o.Store(-1, b.copied(ins, args[1]), ins)
			}
			break
		}
		b.escape(b.copied(ins, args[1]), ins, storedIndex)
	case "max", "min":
		b.reject(ins, args...)
	default:
		b.leave(ins, passedIndex, args...)
	}
	return b.Clean
}

// modeled handles a call that the model implements itself.
func (b *laneBody) modeled(ins ssa.Instruction, op *intrinsic, args []ssa.Value) *lane.Fact {
	if op.is("schedtest.Actor.Index") {
		if f := b.value(args[0]); b.worker() {
			if b.members == nil || !slices.Equal(f.Values, b.handles) {
				b.refuse(ins, "Actor.Index of an actor that the check does not know")
				return b.Clean
			}
			vals := slices.Clone(b.handles)
			for i := range vals {
				vals[i] = b.actorIndex(vals[i])
			}
			return b.Intern(lane.Fact{Values: vals, Index: true})
		}
		return b.Clean
	}
	if op.has(asserts) {
		b.reject(ins, args...)
		return b.Clean
	}
	b.writesArguments(ins, op, args)
	b.runsCode(ins, op, args)
	for i, x := range args {
		b.readsBehind(ins, x)
		// A lock or an atomic keeps to its own words.
		if ptr, ok := x.Type().Underlying().(*types.Pointer); ok && i == 0 && b.value(x).Object != nil && special(ptr.Elem()) != "" {
			continue
		}
		b.leave(ins, passedIndex, x)
	}
	return b.Clean
}

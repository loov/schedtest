package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"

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
	facts    map[factKey]*laneFact
	clean    *laneFact
	closures map[int64]bool // that setup stored in memory
	hidden   bool           // setup data outside the actors' closures leads to an index
	reason   string
	own      map[*ssa.Function]map[int]bool // registers that hold the own index in all calls
	objects  map[string]*laneObject
	// changed holds the setup words that the actors write, by address, struct
	// field or type of the pointer. Their value after setup says little.
	changed       map[int64]bool
	changedFields map[*types.Var]bool
	changedTypes  []types.Type
	scanned       map[*ssa.Function]bool
	unresolved    bool // a worker calls a closure that the scan does not know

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
	wide     map[*ssa.Function]bool
	done     map[string]*laneCall
	depth    int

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
}

// worker reports whether a worker runs the code.
func (g *laneGroup) worker() bool { return g.members != nil || g.anyone }

// laneCall summarizes a call with certain arguments.
type laneCall struct {
	parks   bool // the call can reach a scheduling point
	result  *laneFact
	indexes []bool // the parameters that select a lane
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
		image: s, facts: map[factKey]*laneFact{}, objects: map[string]*laneObject{},
		changed: map[int64]bool{}, changedFields: map[*types.Var]bool{},
		wide: map[*ssa.Function]bool{}, closures: map[int64]bool{},
	}
	c.clean = c.fact(laneFact{})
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
		for _, key := range sortedKeys(c.objects) {
			c.grew = c.settle(c.objects[key]) || c.grew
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
	enter := func(r *root) []*laneFact {
		c.laneGroup = laneGroup{id: c.id + 1, members: r.members}
		for _, i := range r.members {
			c.handles = append(c.handles, int64(l.first+i)+1)
		}
		var facts []*laneFact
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
		var args []*laneFact
		for j, v := range r.fn.Params {
			vals := make([]int64, len(r.regs))
			for i := range vals {
				vals[i] = r.regs[i][len(free)+j]
			}
			args = append(args, c.known(vals, v.Type()))
		}
		c.call(r.fn, free, args, false)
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
		if len(fn.Blocks) == 0 || intrinsic(fn) != "" || k >= len(c.timers) && c.scanned[fn] {
			continue
		}
		free := enter(r)
		c.anyone = c.unresolved
		c.call(fn, free, nil, true)
	}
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
	if !c.quiet && c.reason == "" {
		c.reason = position(ins) + ": " + why
	}
}

// capture returns the lane whose captured index is at addr, or -1.
func (c *laneScan) capture(addr int64) int {
	if addr <= 0 {
		return -1
	}
	return slices.Index(c.indexed.captures, addr)
}

// known returns the fact for a value of type t that setup fixed. The value of a
// number can matter to a worker only through an index, which has a place of
// its own.
func (c *laneScan) known(vals []int64, t types.Type) *laneFact {
	zero := !slices.ContainsFunc(vals, func(x int64) bool { return x != 0 })
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		if zero {
			return c.fact(laneFact{null: true})
		}
		if c.traceKind(u.Elem()) == traceHandle {
			return c.fact(laneFact{vals: vals})
		}
		leads := slices.ContainsFunc(vals, func(x int64) bool { return c.capture(x) >= 0 })
		if leads || !slices.Contains(vals, 0) {
			return c.fact(laneFact{vals: vals, leads: leads})
		}
	case *types.Slice, *types.Signature, *types.Map, *types.Struct:
		if _, record := u.(*types.Struct); zero && !record {
			return c.fact(laneFact{null: true})
		}
		if !slices.Contains(vals, 0) && special(t) == "" {
			return c.fact(laneFact{vals: vals})
		}
	}
	return c.clean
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
			return ownLane
		}
	}
	return unrelated
}

// call analyzes a call of fn. An escaped function can be called by anyone, with
// unknown arguments.
func (c *laneScan) call(fn *ssa.Function, free, args []*laneFact, escaped bool) *laneCall {
	if c.wide[fn] {
		args = slices.Clone(args)
		for i, f := range args {
			if f.vals != nil && !f.index && hasInfo(fn.Params[i].Type(), types.IsInteger) {
				t := f.laneTaint
				t.ordered = true
				args[i] = c.fact(laneFact{laneTaint: t})
			}
		}
	}
	for len(free) < len(fn.FreeVars) {
		free = append(slices.Clip(free), c.clean)
	}
	for len(args) < len(fn.Params) {
		args = append(slices.Clip(args), c.clean)
	}
	key := fmt.Sprintf("%d %p %v", c.id, fn, escaped)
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
	r := &laneCall{indexes: make([]bool, len(fn.Params)), running: true}
	if c.depth > 200 || len(c.guess) > scanLimit {
		c.giveUp()
	}
	if c.gaveUp {
		return &laneCall{parks: true, result: c.clean, indexes: r.indexes}
	}
	c.guess[key] = r
	mark := len(c.order)
	for range 20 {
		next := c.body(key, fn, free, args, escaped)
		used := r.used
		if !used || next.parks == r.parks && next.result == r.result && slices.Equal(next.indexes, r.indexes) {
			c.guess[key] = next
			c.order = append(c.order, key)
			return next
		}
		// The calls below saw the wrong result of a recursive call.
		for _, k := range c.order[mark:] {
			delete(c.guess, k)
		}
		c.order = c.order[:mark]
		r = &laneCall{parks: next.parks, result: next.result, indexes: next.indexes, running: true}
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
	env     map[ssa.Value]*laneFact
	stops   []int // positions in the code that can suspend the actor
	bodyVisits
}

func (c *laneScan) body(key string, fn *ssa.Function, free, args []*laneFact, escaped bool) *laneCall {
	c.depth++
	defer func() { c.depth-- }()
	b := &laneBody{
		laneScan: c, laneCall: &laneCall{indexes: make([]bool, len(fn.Params))},
		key: key, f: c.program.function(fn), fn: fn, escaped: escaped, env: map[ssa.Value]*laneFact{},
		bodyVisits: bodyVisits{counters: map[*ssa.BasicBlock]int{}, roles: map[ssa.Value]bool{}},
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
		own := f != nil && f.index && f.vals != nil
		for k, x := range b.members {
			own = own && f.vals[k] == l.idBase+int64(x)
		}
		was, seen := regs[i]
		regs[i] = own && (was || !seen)
	}
}

// value returns the fact of an operand.
func (b *laneBody) value(x ssa.Value) *laneFact {
	switch x := x.(type) {
	case *ssa.Const:
		switch t := x.Type().Underlying().(type) {
		case *types.Basic:
			if t.Info()&types.IsInteger != 0 && x.Value != nil {
				return b.number(b.constant(x))
			}
		case *types.Pointer, *types.Slice, *types.Signature, *types.Map, *types.Chan, *types.Interface:
			return b.fact(laneFact{null: true})
		}
	case *ssa.Function:
		return b.fact(laneFact{fn: x})
	case *ssa.Global:
		if b.mutable(x) {
			return b.fact(laneFact{vals: slices.Repeat([]int64{b.receivers[x]}, b.width())})
		}
	default:
		if f := b.env[x]; f != nil {
			return f
		}
	}
	return b.clean
}

func (c *laneScan) mutable(g *ssa.Global) bool {
	addr := c.receivers[g]
	return addr != 0 && !c.receiverWords[addr]
}

const (
	storedIndex = "the actor index is stored where the check does not follow it"
	passedIndex = "the actor index is passed to a call that the check does not follow"
	mixedIndex  = "the actor index is mixed with another value"
)

// eval returns what an instruction computes and records what it does. Every
// case follows the index or refuses it.
func (b *laneBody) eval(pc int, ins ssa.Instruction) *laneFact {
	f := b.clean
	switch x := ins.(type) {
	case *ssa.Alloc:
		f = b.fact(laneFact{object: b.object(x)})
	case *ssa.MakeSlice:
		b.reject(ins, x.Len, x.Cap)
		f = b.fact(laneFact{object: b.object(x)})
	case *ssa.MakeClosure:
		free := make([]*laneFact, len(x.Bindings))
		for i, v := range x.Bindings {
			free[i] = b.value(v)
		}
		f = b.fact(laneFact{fn: x.Fn.(*ssa.Function), free: free})
	case *ssa.Phi:
		f = b.phi(x)
	case *ssa.UnOp:
		if x.Op == token.MUL {
			f = b.loadFrom(x)
		}
		if x.Op == token.ARROW || x.Op == token.MUL && b.sharedMemory {
			b.stops = append(b.stops, pc)
		}
		if x.Op != token.MUL {
			b.reject(ins, x.X)
		}
	case *ssa.Store:
		b.store(x, b.value(x.Addr), b.value(x.Val))
		if b.sharedMemory {
			b.stops = append(b.stops, pc)
		}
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
			f = b.clean
		}
	case *ssa.ChangeType:
		f = b.value(x.X)
	case *ssa.Extract:
		if p := b.value(x.Tuple).part(int64(x.Index)); p != nil {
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
		b.stops = append(b.stops, pc)
		b.leave(ins, storedIndex, x.X)
	case *ssa.Select:
		b.stops = append(b.stops, pc)
		for _, s := range x.States {
			if s.Send != nil {
				b.leave(ins, storedIndex, s.Send)
			}
		}
	case *ssa.MakeInterface:
		if f = b.value(x.X); f.holdsIndex() {
			b.refuse(ins, "the actor index is converted to an interface")
			f = b.clean
		}
		f = b.fact(laneFact{object: f.object, offset: f.offset, fn: f.fn, free: f.free, parts: f.parts})
	case *ssa.If, *ssa.Jump, *ssa.Panic, *ssa.Range, *ssa.Next, *ssa.MakeMap, *ssa.MakeChan:
		b.reject(ins, operandsOf(ins)...)
	case *ssa.TypeAssert:
		// The value can be used through its new type unseen.
		if o := b.value(x.X); o.object != nil || o.fn != nil {
			b.leave(ins, storedIndex, x.X)
		}
	case *ssa.MapUpdate:
		b.subscript(ins, x.Map, x.Key)
		b.leave(ins, storedIndex, x.Key, x.Value)
	case *ssa.Index:
		b.subscript(ins, x.X, x.Index)
	case *ssa.Lookup:
		b.subscript(ins, x.X, x.Index)
	default:
		b.leave(ins, "the actor index flows into "+kindName(ins)+", which the check does not follow", operandsOf(ins)...)
	}
	return b.visit(pc, ins, f)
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

func kindName(ins ssa.Instruction) string {
	return strings.TrimPrefix(fmt.Sprintf("%T", ins), "*ssa.")
}

// reject refuses an instruction that uses an index in some other way.
func (b *laneBody) reject(ins ssa.Instruction, xs ...ssa.Value) {
	for _, x := range xs {
		if x != nil && b.value(x).holdsIndex() {
			b.refuse(ins, "the actor index flows into "+kindName(ins)+", which the check does not follow")
		}
	}
}

// subscript refuses an index that selects an element of coll.
func (b *laneBody) subscript(ins ssa.Instruction, coll, index ssa.Value) {
	if b.value(index).holdsIndex() {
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

func (c *laneScan) escape(f *laneFact, ins ssa.Instruction, why string) {
	if c.quiet {
		return
	}
	if f.holdsIndex() {
		c.refuse(ins, why)
	}
	c.outlives(f, ins)
	if o := f.object; o != nil && !o.escaped {
		o.escaped, c.grew = true, true
		for _, cell := range o.cells {
			c.escape(cell, ins, why)
		}
	}
	for _, p := range f.parts {
		c.escape(p.laneFact, ins, why)
	}
	if f.fn != nil && len(f.fn.Blocks) > 0 && intrinsic(f.fn) == "" {
		c.call(f.fn, f.free, nil, true)
	}
}

// object returns what stands for the memory that an instruction allocates.
func (b *laneBody) object(x ssa.Value) *laneObject {
	key := b.key + " " + x.Name()
	if b.wide[b.fn] {
		key = fmt.Sprintf("%d %p %s", b.id, b.fn, x.Name())
	}
	o := b.objects[key]
	if o == nil {
		o = &laneObject{alloc: x, stores: map[int64][]laneStore{}, group: b.laneGroup}
		b.objects[key] = o
	}
	return o
}

func (b *laneBody) phi(x *ssa.Phi) *laneFact {
	var f *laneFact
	for _, edge := range x.Edges {
		if _, fixed := edge.(*ssa.Const); !fixed && b.env[edge] == nil {
			if _, ok := b.f.slots[edge]; ok {
				continue // not evaluated yet
			}
		}
		next, ok := b.join(f, b.value(edge))
		if !ok {
			b.refuse(x, mixedIndex)
		}
		for _, was := range []*laneFact{f, b.value(edge)} {
			if lost(was, next) {
				b.escape(was, x, mixedIndex)
			}
		}
		f = next
	}
	return f
}

// loadFrom reads memory.
func (b *laneBody) loadFrom(x *ssa.UnOp) *laneFact {
	ptr := b.value(x.X)
	t, n := x.Type(), width(x.Type())
	switch {
	case ptr.object != nil:
		return b.loadObject(ptr.object, ptr.offset, n)
	case ptr.leads:
		vals := make([]int64, len(ptr.vals))
		for i, addr := range ptr.vals {
			vals[i] = b.load(addr)
			if b.members == nil || b.capture(addr) != b.members[i] {
				b.refuse(x, "the index of another actor is read")
				return b.clean
			}
		}
		return b.fact(laneFact{vals: vals, index: true})
	case b.fixedWords(ptr.vals, n) && !b.changes(x, ptr.vals):
		vals := make([]int64, len(ptr.vals))
		for i, addr := range ptr.vals {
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
	case ptr.vals == nil && b.hidden && b.worker() && types.Identical(b.indexType(), t):
		b.refuse(x, "a pointer that the check does not follow can lead to the actor index")
	}
	return b.clean
}

// changes reports whether an actor can write the words that x loads.
func (b *laneBody) changes(x *ssa.UnOp, vals []int64) bool {
	n := width(x.Type())
	for _, addr := range vals {
		for at := addr; at < addr+n; at++ {
			if b.changed[at] {
				return true
			}
		}
	}
	if addr, ok := x.X.(*ssa.FieldAddr); ok && b.changedFields[pointed(addr)] {
		return true
	}
	return slices.ContainsFunc(b.changedTypes, func(t types.Type) bool { return types.Identical(t, x.Type()) })
}

// indexType returns the type of the variable that holds the index.
func (c *laneScan) indexType() types.Type {
	if c.indexed.id != nil {
		return c.indexed.id
	}
	return types.Typ[types.Int]
}

// writes records that an actor stores n words of type t through a pointer.
func (b *laneBody) writes(addr ssa.Value, ptr *laneFact, n int64, t types.Type) {
	if b.quiet || ptr.object != nil {
		return
	}
	if len(ptr.vals) > 0 {
		for _, x := range ptr.vals {
			for at := x; at < min(x+n, b.fixedEnd); at++ {
				b.grew = b.grew || !b.changed[at]
				b.changed[at] = true
			}
		}
		return
	}
	if f, ok := addr.(*ssa.FieldAddr); ok {
		b.grew = b.grew || !b.changedFields[pointed(f)]
		b.changedFields[pointed(f)] = true
	} else if !slices.ContainsFunc(b.changedTypes, func(old types.Type) bool { return types.Identical(t, old) }) {
		b.changedTypes, b.grew = append(b.changedTypes, t), true
	}
}

func (b *laneBody) store(x *ssa.Store, ptr, f *laneFact) {
	t := x.Val.Type()
	if ptr.leads {
		b.refuse(x, "the actor index changes")
	}
	b.writes(x.Addr, ptr, width(t), t)
	if o := ptr.object; o != nil {
		if !b.quiet {
			o.store(ptr.offset, b.stored(f, x.Addr, x.Val, x), x)
		}
		if !o.escaped {
			return
		}
		// The variable as a whole tells what it keeps of the lanes.
		t := f.laneTaint
		t.kept = laneKept{}
		f = b.taint(f, t)
	}
	b.escape(b.stored(b.update(ptr, f), x.Addr, x.Val, x), x, storedIndex)
}

func (b *laneBody) fieldAddr(x *ssa.FieldAddr) *laneFact {
	ptr := b.value(x.X)
	at := offset(x.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct), x.Field)
	switch {
	case ptr.object != nil:
		if ptr.offset < 0 {
			at = -1
		} else {
			at += ptr.offset
		}
		return b.fact(laneFact{object: ptr.object, offset: at})
	case ptr.vals != nil:
		return b.addresses(ptr.vals, at)
	}
	return b.clean
}

// addresses returns the fact for pointers that lie at words after vals.
func (b *laneBody) addresses(vals []int64, at int64) *laneFact {
	vals = slices.Clone(vals)
	leads := false
	for i := range vals {
		vals[i] += at
		leads = leads || b.capture(vals[i]) >= 0
	}
	return b.fact(laneFact{vals: vals, leads: leads})
}

func (b *laneBody) field(x *ssa.Field) *laneFact {
	f := b.value(x.X)
	at := offset(x.X.Type().Underlying().(*types.Struct), x.Field)
	n := width(x.Type())
	if f.vals != nil {
		vals := make([]int64, len(f.vals))
		for i, id := range f.vals {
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
		if p := f.part(at); p != nil {
			return p
		}
		return b.clean
	}
	var parts []lanePart
	for _, p := range f.parts {
		if p.at >= at && p.at < at+n {
			parts = append(parts, lanePart{p.at - at, p.laneFact})
		}
	}
	return b.structured(parts)
}

// elements returns the address of the first element and the length of a slice or
// of the array that x points to, if setup fixed them.
func (b *laneBody) elements(x ssa.Value) (base, n []int64) {
	f := b.value(x)
	if f.vals == nil {
		return nil, nil
	}
	switch t := x.Type().Underlying().(type) {
	case *types.Slice:
		for _, id := range f.vals {
			base, n = append(base, b.values[id][0]), append(n, b.values[id][1])
		}
	case *types.Pointer:
		if a, ok := t.Elem().Underlying().(*types.Array); ok {
			base, n = f.vals, slices.Repeat([]int64{a.Len()}, len(f.vals))
		}
	}
	return base, n
}

func (b *laneBody) indexAddr(x *ssa.IndexAddr) *laneFact {
	coll, index := b.value(x.X), b.value(x.Index)
	size := width(x.Type().Underlying().(*types.Pointer).Elem())
	base, n := b.elements(x.X)
	var addrs []int64
	if base != nil && index.vals != nil {
		for i, at := range index.vals {
			if at < 0 || at >= n[i] {
				addrs = nil
				break
			}
			addrs = append(addrs, base[i]+at*size)
		}
	}
	switch {
	case coll.null:
		// Every worker panics.
	case index.holdsIndex():
		if addrs == nil || b.relate(addrs, size) == unrelated {
			if addrs != nil && b.namesLanes(addrs) {
				b.refuse(x, "the actor index selects an element of "+nameOf(x.X)+" other than the actor's own lane")
			} else {
				b.subscript(x, x.X, x.Index)
			}
			return b.clean
		}
		return b.addresses(addrs, 0)
	case coll.object != nil:
		at := int64(-1)
		if coll.offset >= 0 && index.vals != nil {
			at = coll.offset + index.vals[0]*size
		}
		return b.fact(laneFact{object: coll.object, offset: at})
	case addrs != nil:
		return b.addresses(addrs, 0)
	}
	return b.clean
}

// namesLanes reports whether an address lies in the slots.
func (c *laneScan) namesLanes(addrs []int64) bool {
	return slices.ContainsFunc(addrs, func(at int64) bool { i, _ := c.indexed.column(at); return i >= 0 })
}

func (b *laneBody) slice(x *ssa.Slice) *laneFact {
	coll := b.value(x.X)
	base, n := b.elements(x.X)
	index := false
	bounds := [3][]int64{}
	known := base != nil
	for i, v := range []ssa.Value{x.Low, x.High, x.Max} {
		if v == nil {
			continue
		}
		f := b.value(v)
		index = index || f.holdsIndex()
		bounds[i] = f.vals
		known = known && f.vals != nil
	}
	_, text := x.X.Type().Underlying().(*types.Basic)
	if text || !known {
		if index {
			b.refuse(x, "the actor index is sliced")
		}
		if coll.object != nil {
			at := coll.offset
			if x.Low != nil {
				at = -1
			}
			return b.fact(laneFact{object: coll.object, offset: at})
		}
		return b.clean
	}
	elem := x.Type().Underlying().(*types.Slice).Elem()
	size := width(elem)
	heads := make([]int64, len(base))
	lanes := make([]int64, len(base))
	single := true
	for i := range base {
		limit := n[i]
		if _, ok := x.X.Type().Underlying().(*types.Slice); ok {
			limit = b.values[coll.vals[i]][2]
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
		return b.clean
	}
	return b.fact(laneFact{vals: heads})
}

func (b *laneBody) binOp(x *ssa.BinOp) *laneFact {
	l, r := b.value(x.X), b.value(x.Y)
	index := l.holdsIndex() || r.holdsIndex()
	if comparison(x.Op) {
		if index && !b.agree(x.Op, l, r) && b.others(x) == nil {
			b.refuse(x, "the actor index is compared with a value, which can tell the workers apart")
		}
		b.compareLanes(x, l, r)
		return b.clean
	}
	if l.vals != nil && r.vals != nil && (!index || len(b.members) > 1 || b.indexed.n == 1) {
		if vals, ok := calculate(x.Op, l.vals, r.vals, x.Type()); ok {
			return b.fact(laneFact{vals: vals, index: index})
		}
	}
	if index {
		b.refuse(x, "the actor index takes part in arithmetic that the check does not follow")
	}
	return b.clean
}

// agree reports whether a comparison gives every worker the same result, as a
// check of the index against the number of lanes does.
func (b *laneBody) agree(op token.Token, l, r *laneFact) bool {
	if l.vals == nil || r.vals == nil || len(b.members) < 2 && b.indexed.n > 1 {
		return false
	}
	var first bool
	for i, x := range l.vals {
		y := r.vals[i]
		var same bool
		switch op {
		case token.EQL:
			same = x == y
		case token.NEQ:
			same = x != y
		case token.LSS:
			same = x < y
		case token.LEQ:
			same = x <= y
		case token.GTR:
			same = x > y
		case token.GEQ:
			same = x >= y
		}
		if i > 0 && same != first {
			return false
		}
		first = same
	}
	return true
}

// others returns the counter of a loop over all lanes that x compares with the
// lane of the actor, to treat its own lane differently from the others.
func (b *laneBody) others(x *ssa.BinOp) *laneFact {
	if x.Op != token.EQL && x.Op != token.NEQ || b.members == nil {
		return nil
	}
	for _, ins := range uses(x) {
		switch ins.(type) {
		case *ssa.If, *ssa.BinOp, *ssa.UnOp, *ssa.Phi, *ssa.DebugRef:
		default:
			return nil // the result leaves the loop in another way
		}
	}
	for _, way := range [][2]ssa.Value{{x.X, x.Y}, {x.Y, x.X}} {
		id, counter := b.value(way[0]), plain(way[1])
		if !id.index || !slices.EqualFunc(id.vals, b.members, func(v int64, i int) bool { return v == int64(i) }) {
			continue
		}
		for header, body := range b.findLoops() {
			end := endingIf(header)
			if end == nil || !body[x.Block()] || b.counts(header) != int64(b.indexed.n) {
				continue
			}
			if cond, ok := end.Cond.(*ssa.BinOp); ok && plain(cond.X) == counter {
				return b.value(counter)
			}
		}
	}
	return nil
}

// compareLanes refuses to compare the address of the own lane with that of a
// lane at a fixed position, which is a comparison of their indices.
func (b *laneBody) compareLanes(x *ssa.BinOp, l, r *laneFact) {
	ptr, ok := x.X.Type().Underlying().(*types.Pointer)
	if !ok || b.members == nil {
		return
	}
	size := width(ptr.Elem())
	for _, f := range [][2]*laneFact{{l, r}, {r, l}} {
		if f[0].vals != nil && b.relate(f[0].vals, size) == ownLane && (f[1].vals != nil && b.relate(f[1].vals, size) == unrelated || f[1].kept.on) {
			b.refuse(x, "the actor's lane is compared with one at a fixed position")
		}
	}
}

func (b *laneBody) returns(x *ssa.Return) {
	var f *laneFact
	if len(x.Results) == 1 {
		f = b.value(x.Results[0])
	} else {
		var parts []lanePart
		for i, v := range x.Results {
			parts = append(parts, lanePart{int64(i), b.value(v)})
		}
		f = b.structured(parts)
	}
	if b.escaped {
		b.leave(x, "a closure returns the actor index where the check does not follow it", x.Results...)
	}
	f = b.visitResult(x, f)
	old := b.laneCall.result
	next, ok := b.join(old, f)
	if !ok {
		b.refuse(x, mixedIndex)
	}
	for _, was := range []*laneFact{old, f} {
		if lost(was, next) {
			b.escape(was, x, mixedIndex)
		}
	}
	b.laneCall.result = next
}

// callee resolves the function that a call runs and what it captured, or
// returns nil.
func (b *laneBody) callee(com *ssa.CallCommon) (*ssa.Function, []*laneFact) {
	f := b.value(com.Value)
	fn, free := com.StaticCallee(), f.free
	switch {
	case com.IsInvoke():
		return nil, nil
	case fn == nil && f.fn != nil:
		fn = f.fn
	case fn == nil && f.vals != nil:
		for _, id := range f.vals {
			if id <= 0 {
				return nil, nil
			}
			data := b.values[id]
			if data[0] < 0 || fn != nil && fn != b.list[data[0]].fn {
				return nil, nil
			}
			fn = b.list[data[0]].fn
		}
		for j, v := range fn.FreeVars {
			vals := make([]int64, len(f.vals))
			for i, id := range f.vals {
				vals[i] = b.values[id][1+j]
			}
			free = append(free, b.known(vals, v.Type()))
		}
	}
	if impl := b.replacements[fn]; impl != nil {
		fn = impl
	}
	return fn, free
}

func (b *laneBody) callOf(pc int, ins ssa.CallInstruction) *laneFact {
	com := ins.Common()
	stop := func() {
		b.stops = append(b.stops, pc)
		if _, ok := ins.(*ssa.Defer); ok {
			b.deferred = true
		}
	}
	if fn, ok := com.Value.(*ssa.Builtin); ok {
		return b.builtin(ins, fn.Name(), com.Args)
	}
	fn, free := b.callee(com)
	name := intrinsic(fn)
	if cancelFunc(com.Value.Type()) {
		name = "context.cancel"
	}
	switch {
	case name != "":
		if canPark(name) || b.yields[fn] {
			stop()
		}
		return b.intrinsic(ins, name, com.Args)
	case fn == nil && b.value(com.Value).null && !com.IsInvoke():
		return b.clean // it panics
	case fn == nil || len(fn.Blocks) == 0:
		stop()
		if com.IsInvoke() {
			b.leave(ins, passedIndex, com.Value)
		}
		b.leave(ins, passedIndex, com.Args...)
		b.anyCall(com)
		return b.clean
	}
	args := make([]*laneFact, len(com.Args))
	for i, v := range com.Args {
		args[i] = b.value(v)
	}
	r := b.call(fn, free, args, false)
	if r.parks || b.yields[fn] {
		stop()
	}
	b.selected(r, com.Args)
	if r.result == nil {
		return b.clean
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
		b.unresolved = b.unresolved || b.worker()
		return
	}
	iface := com.Value.Type().Underlying().(*types.Interface)
	for _, d := range b.tables {
		if fn := d.methods[com.Method.Id()]; fn != nil && len(fn.Blocks) > 0 && intrinsic(fn) == "" && types.Implements(d.typ, iface) {
			b.call(fn, nil, nil, true)
		}
	}
}

func (b *laneBody) builtin(ins ssa.Instruction, name string, args []ssa.Value) *laneFact {
	switch name {
	case "len", "cap":
		if _, n := b.elements(args[0]); n != nil && name == "len" && same(n) {
			return b.number(n[0])
		}
	case "append":
		f, call := b.value(args[0]), ins.(*ssa.Call)
		if f.null {
			f = b.fact(laneFact{object: b.object(call)})
		}
		if f.object == nil || f.object.escaped {
			b.leave(ins, storedIndex, args...)
			return b.clean
		}
		if added := b.copied(args[1]); !b.quiet {
			f.object.store(-1, b.stored(added, nil, args[1], ins), ins)
		}
		return b.fact(laneFact{object: f.object, offset: -1})
	case "copy", "clear":
		if base, n := b.elements(args[0]); base != nil {
			elem := args[0].Type().Underlying().(*types.Slice).Elem()
			for i := range base {
				b.writes(args[0], b.fact(laneFact{vals: base[i : i+1]}), n[i]*width(elem), elem)
			}
		}
		if name == "clear" {
			break
		}
		if o := b.value(args[0]).object; o != nil && !o.escaped {
			if !b.quiet {
				o.store(-1, b.stored(b.copied(args[1]), nil, args[1], ins), ins)
			}
			break
		}
		b.escape(b.copied(args[1]), ins, storedIndex)
	case "max", "min":
		b.reject(ins, args...)
	default:
		b.leave(ins, passedIndex, args...)
	}
	return b.clean
}

// intrinsic handles a call that the model implements itself.
func (b *laneBody) intrinsic(ins ssa.Instruction, name string, args []ssa.Value) *laneFact {
	if name == "schedtest.Actor.Index" {
		if f := b.value(args[0]); b.worker() {
			if b.members == nil || !slices.Equal(f.vals, b.handles) {
				b.refuse(ins, "Actor.Index of an actor that the check does not know")
				return b.clean
			}
			vals := slices.Clone(b.handles)
			for i := range vals {
				vals[i]--
			}
			return b.fact(laneFact{vals: vals, index: true})
		}
		return b.clean
	}
	if assertion(name) {
		b.reject(ins, args...)
		return b.clean
	}
	for i, x := range args {
		f := b.value(x)
		// A lock or an atomic keeps to its own words.
		if ptr, ok := x.Type().Underlying().(*types.Pointer); ok && i == 0 && f.object != nil && special(ptr.Elem()) != "" {
			continue
		}
		b.escape(f, ins, passedIndex)
	}
	return b.clean
}

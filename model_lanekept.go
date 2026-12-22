package schedtest

import (
	"fmt"
	"go/token"
	"go/types"
	"iter"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// An actor that looks at the lanes one step at a time sees some of them before
// a step and others after it, so lanes stop being alike before it starts. No
// state shows that, only the code does.
//
// Within one step the scenario promises to treat the lanes alike. So the scan
// looks for a value that comes from a lane at a fixed position and is still in
// use after a step, and for a loop that selects lanes by its counter and takes
// a step in between. The result of a loop over all lanes that takes no step
// depends on their positions too, unless the scan recognizes a sum, a largest
// value or the like. A sum of the same value of every lane does not.
//
// A pointer to a lane or a chosen index is fine to keep, since the state shows
// which lane it names.

// laneTaint tells how a value depends on the position of a lane.
type laneTaint struct {
	kept laneKept
	// origins lists where a number comes from: loop counters, choices and
	// constants of the setup. Ordered numbers depend on nothing else but
	// constants. A vague one also depends on something unknown.
	origins []int
	ordered bool
	vague   bool
}

// laneKept describes a value read from lanes at positions that the code fixes.
type laneKept struct {
	on    bool
	fixed bool    // apart from loop counters
	lanes laneSet // that it comes from
	// form spells what was done to the value of each lane and op what
	// combined them. Two values of the same form are alike apart from the
	// lanes.
	form, op string
	loops    string // origins of the counters that selected a lane
}

// unlike is the form of a value that treats the lanes in different ways.
const unlike = "?"

// laneOrigin is a place that numbers come from. If a number selects a lane and
// the origin is bad for that, no lanes trade places.
type laneOrigin struct {
	choice   bool
	selected bool
	bad      string // position
	// loop is the loop that counts, if any, and count how many numbers it
	// goes through, starting at 0, or -1 if that is not known.
	loop  map[*ssa.BasicBlock]bool
	count int64
	// uneven tells that the loop does not treat all numbers alike. Later
	// passes have to know.
	uneven bool
}

type laneVisits struct {
	found string // position of the first visit over several steps
	// reads tells that an actor reads lanes by position. A panic that ends
	// such a loop shows the position to the code that recovers.
	reads     bool
	recovers  string // position of a call of recover
	sources   []laneOrigin
	originIDs map[string]int
	laneTypes []types.Type
	leading   map[types.Type]bool
}

type bodyVisits struct {
	loops    map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool // blocks by header
	counters map[*ssa.BasicBlock]int
	roles    map[ssa.Value]bool // registers that select a lane, and if ordered
	deferred bool               // a deferred call can suspend the actor
	holding  ssa.Instruction    // a deferred call that keeps a value of a lane
}

// settled is the origin of numbers that setup fixed and no actor changes.
const settled = 0

func (c *laneScan) startVisits() {
	c.originIDs, c.leading = map[string]int{}, map[types.Type]bool{}
	c.origin("settled")
	for addr, set := range c.indexed.names {
		if set == 0 {
			continue
		}
		typ := c.elementType(int64(addr))
		if typ != nil && !slices.Contains(c.laneTypes, typ) {
			c.laneTypes = append(c.laneTypes, typ)
		}
	}
}

// elementType returns the element type of the setup object at addr.
func (c *laneScan) elementType(addr int64) types.Type {
	i := c.objectAt(addr)
	if i < 0 {
		return nil
	}
	typ := c.image.objects[i].elem
	for {
		if _, ok := typ.(*backing); ok {
			return nil
		}
		a, ok := typ.Underlying().(*types.Array)
		if !ok || special(typ) != "" {
			return c.canonical(typ)
		}
		typ = a.Elem()
	}
}

func (c *laneScan) resetVisits() {
	c.found, c.reads, c.recovers = "", false, ""
	c.indexed.indexes = map[*ssa.Function][]int{}
	for i, o := range c.sources {
		c.sources[i] = laneOrigin{loop: o.loop, count: o.count, uneven: o.uneven}
	}
}

func (c *laneScan) finishVisits() {
	for _, o := range c.sources {
		if o.selected && o.bad != "" {
			c.visits(o.bad)
		}
	}
	if c.reads && c.recovers != "" {
		c.visits(c.recovers)
	}
	if c.gaveUp {
		c.visits("code too large to follow")
	}
	c.indexed.scan = c.found
}

func (c *laneScan) visits(at string) {
	if !c.quiet && c.found == "" {
		c.found = at
	}
}

// origin returns the number of the origin with a key.
func (c *laneScan) origin(key string) int {
	id, ok := c.originIDs[key]
	if !ok {
		id = len(c.sources)
		c.originIDs[key] = id
		c.sources = append(c.sources, laneOrigin{})
	}
	return id
}

func (c *laneScan) spoil(origins []int, ins ssa.Instruction) {
	for _, o := range origins {
		if !c.quiet && c.sources[o].choice && c.sources[o].bad == "" {
			c.sources[o].bad = position(ins)
		}
	}
}

// taint returns f with another taint.
func (c *laneScan) taint(f *laneFact, t laneTaint) *laneFact {
	next := *f
	next.laneTaint = t
	return c.fact(next)
}

// inOrder reports whether a number is constant or follows a counter.
func (f *laneFact) inOrder() bool {
	return f.ordered || f.null || f.vals != nil && !f.index
}

func (f *laneFact) unclear() bool {
	return f.vague || !f.inOrder() && !f.index && len(f.origins) == 0
}

// depends combines what two numbers come from.
func depends(a, b *laneFact) laneTaint {
	t := laneTaint{origins: slices.Concat(a.origins, b.origins), ordered: a.inOrder() && b.inOrder()}
	slices.Sort(t.origins)
	t.origins = slices.Compact(t.origins)
	if len(t.origins) == 0 {
		t.origins = nil
	}
	t.vague = (a.unclear() || b.unclear()) && len(t.origins) > 0
	return t
}

// joinTaints returns the taint of a value that is either a or b.
func joinTaints(a, b *laneFact) laneTaint {
	t := depends(a, b)
	t.kept = a.kept.or(b.kept)
	return t
}

func joinLoops(a, b string) string {
	for _, l := range strings.Fields(b) {
		if !slices.Contains(strings.Fields(a), l) {
			a = strings.TrimSpace(a + " " + l)
		}
	}
	return a
}

// or returns what holds for one of two values.
func (k laneKept) or(o laneKept) laneKept {
	if k == o {
		return k
	}
	return laneKept{on: true, fixed: k.fixed || o.fixed, lanes: k.lanes | o.lanes, form: unlike, loops: joinLoops(k.loops, o.loops)}
}

// then returns what holds after an operation on the value.
func (k laneKept) then(step string) laneKept {
	if !k.on || k.form == unlike {
		return k
	}
	if k.op != "" {
		k.form, k.op = fmt.Sprintf("(%s%s%d)", k.form, k.op, bits.OnesCount64(uint64(k.lanes))), ""
	}
	if k.form += step; len(k.form) > 200 {
		k.form = unlike
	}
	return k
}

// combine returns what holds after an operation whose operands can trade
// places. Once it has treated every lane alike, nothing is left.
func (c *laneScan) combine(a, b laneKept, op string) laneKept {
	switch {
	case !a.on && !b.on:
		return a
	case !a.on:
		a, b = b, a
		fallthrough
	case !b.on:
		if a.op != op {
			a = a.then("")
		}
		a.op = op
		return a
	case a.form == unlike || a.form != b.form || a.op != "" && a.op != op || b.op != "" && b.op != op || a.lanes&b.lanes != 0 || a.loops != b.loops:
		return laneKept{on: true, fixed: a.fixed || b.fixed, lanes: a.lanes | b.lanes, form: unlike, loops: joinLoops(a.loops, b.loops)}
	}
	a.lanes, a.op = a.lanes|b.lanes, op
	if a.lanes == c.indexed.all && a.loops == "" {
		return laneKept{}
	}
	return a
}

// holds returns what a value keeps, directly or in what it points to.
func (c *laneScan) holds(f *laneFact) laneKept {
	k := f.kept
	add := func(o laneKept) {
		if o.on && !k.on {
			k = o
		} else if o.on {
			k = k.or(o)
		}
	}
	if f.object != nil {
		add(f.object.kept)
	}
	for _, g := range f.free {
		add(c.holds(g))
	}
	for _, p := range f.parts {
		add(c.holds(p.laneFact))
	}
	return k
}

// keptCells returns what the contents of a variable keep. A table with the same
// value of every lane treats them alike.
func (c *laneScan) keptCells(cells map[int64]*laneFact) laneKept {
	addrs := make([]int64, 0, len(cells))
	for at := range cells {
		addrs = append(addrs, at)
	}
	slices.Sort(addrs)
	var k laneKept
	for _, at := range addrs {
		if cell := c.holds(cells[at]); cell.on {
			k = c.combine(k, cell, ",")
		}
	}
	return k
}

// stored returns what a variable keeps of f. A loop over the lanes that adds up
// what it reads treats them alike.
func (b *laneBody) stored(f *laneFact, addr ssa.Value, val ssa.Value, ins ssa.Instruction) *laneFact {
	t := f.laneTaint
	self := func(v ssa.Value) bool {
		load, ok := v.(*ssa.UnOp)
		return ok && load.Op == token.MUL && addr != nil && sameAddress(load.X, addr)
	}
	if t.kept.on && !t.kept.fixed {
		switch {
		case b.sumsAll(val, addr, self, b.loopsOf(t.kept)):
			t.kept = laneKept{}
		case addr != nil && b.within(addr, t.kept):
		default:
			t.kept = uneven
		}
	}
	if !t.kept.on && (addr == nil || !b.value(addr).kept.on) {
		origins := t.origins
		if addr != nil {
			origins = slices.Concat(origins, b.value(addr).origins)
		}
		if b.found(ins.Block(), origins) || b.partly(ins, addr, val, self) {
			t.kept = uneven
		}
	}
	return b.taint(f, t)
}

// uneven is what a loop keeps that does not treat the lanes alike.
var uneven = laneKept{on: true, fixed: true, form: unlike}

// copied returns what a copy of the elements of x keeps.
func (b *laneBody) copied(x ssa.Value) *laneFact {
	f := b.value(x)
	if f.object != nil {
		f = b.loadObject(f.object, -1, 1)
	}
	s, ok := x.Type().Underlying().(*types.Slice)
	if !ok {
		return f
	}
	base, n := b.elements(x)
	lanes := f.vals == nil && b.value(x).object == nil && !f.null && b.leadsToLanes(s.Elem())
	for i := range base {
		lanes = lanes || b.names(base[i], n[i]*width(s.Elem())) != 0
	}
	if lanes {
		return b.fact(laneFact{laneTaint: laneTaint{kept: uneven}})
	}
	return f
}

// loopsOf returns the counters that selected a lane.
func (c *laneScan) loopsOf(k laneKept) []int {
	var out []int
	for _, l := range strings.Fields(k.loops) {
		o, _ := strconv.Atoi(l)
		out = append(out, o)
	}
	return out
}

// within reports whether every loop that selected a lane makes a new variable
// addr each time.
func (b *laneBody) within(addr ssa.Value, k laneKept) bool {
	for f, ok := addr.(*ssa.FieldAddr); ok; f, ok = addr.(*ssa.FieldAddr) {
		addr = f.X
	}
	alloc, ok := addr.(*ssa.Alloc)
	for _, o := range b.loopsOf(k) {
		if b.local(o) {
			ok = ok && b.sources[o].loop[alloc.Block()]
		}
	}
	return ok
}

// sameAddress reports whether two expressions name the same variable.
func sameAddress(a, b ssa.Value) bool {
	if a == b {
		return true
	}
	switch a := a.(type) {
	case *ssa.FieldAddr:
		b, ok := b.(*ssa.FieldAddr)
		return ok && a.Field == b.Field && sameAddress(a.X, b.X)
	case *ssa.UnOp:
		b, ok := b.(*ssa.UnOp)
		return ok && a.Op == token.MUL && b.Op == token.MUL && sameAddress(a.X, b.X)
	}
	return false
}

// sumsAll reports whether v and what else a loop stores at addr sum up in the
// same way.
func (b *laneBody) sumsAll(v, addr ssa.Value, self func(ssa.Value) bool, loops []int) bool {
	kind, ok := b.sums(v, self, loops)
	for _, o := range loops {
		if !b.local(o) {
			continue
		}
		for at := range b.sources[o].loop {
			for _, ins := range at.Instrs {
				if x, stores := ins.(*ssa.Store); ok && stores && addr != nil && sameAddress(x.Addr, addr) {
					var other string
					other, ok = b.sums(x.Val, self, loops)
					ok = ok && other == kind
				}
			}
		}
	}
	return ok
}

// sums reports whether v adds something to the running value self that depends
// on neither the order of the lanes nor their positions, given the counters of
// the loops.
func (b *laneBody) sums(v ssa.Value, self func(ssa.Value) bool, loops []int) (kind string, ok bool) {
	alike := func(k string) bool {
		if kind == "" {
			kind = k
		}
		return kind == k
	}
	term := func(v ssa.Value) bool {
		f := b.value(v)
		return !f.kept.fixed && !slices.ContainsFunc(f.origins, func(o int) bool { return slices.Contains(loops, o) })
	}
	seen := map[ssa.Value]bool{}
	if b.namesLane(v) {
		return "", true // the state shows which one
	}
	var walk func(ssa.Value) bool
	edges := func(x *ssa.Phi, in map[*ssa.BasicBlock]bool) bool {
		done := map[int]bool{}
		for _, p := range x.Block().Preds {
			at, _ := p.Instrs[len(p.Instrs)-1].(*ssa.If)
			if at == nil {
				continue
			}
			if phi, i, j := b.larger(at); phi == x && (self(x.Edges[i]) && term(x.Edges[j]) || self(x.Edges[j]) && term(x.Edges[i])) {
				if !alike(fmt.Sprint("larger ", x.Name(), i)) {
					return false
				}
				done[i], done[j] = true, true
			}
		}
		for i, p := range x.Block().Preds {
			if !done[i] && (in == nil || in[p]) && !walk(x.Edges[i]) {
				return false
			}
		}
		return true
	}
	walk = func(v ssa.Value) bool {
		if seen[v] || self(v) {
			return true
		}
		seen[v] = true
		if b.outside(v, loops) {
			return alike(v.Name())
		}
		switch v := v.(type) {
		case *ssa.Phi:
			return edges(v, nil)
		case *ssa.BinOp:
			switch v.Op {
			case token.ADD, token.MUL, token.AND, token.OR, token.XOR:
				if isText(v.Type()) || !alike(v.Op.String()) {
					return false
				}
				return term(v.Y) && walk(v.X) || term(v.X) && walk(v.Y)
			case token.SUB:
				return alike("+") && term(v.Y) && walk(v.X)
			}
		case *ssa.Call:
			if fn, ok := v.Call.Value.(*ssa.Builtin); ok && (fn.Name() == "max" || fn.Name() == "min") && len(v.Call.Args) == 2 {
				x, y := v.Call.Args[0], v.Call.Args[1]
				return alike(fn.Name()) && (term(y) && walk(x) || term(x) && walk(y))
			}
		}
		return false
	}
	if x, ok := v.(*ssa.Phi); ok && self(x) {
		ok = edges(x, b.loops[x.Block()])
		return kind, ok
	}
	ok = walk(v)
	return kind, ok
}

// outside reports whether v has the same value while the loops run.
func (b *laneBody) outside(v ssa.Value, loops []int) bool {
	ins, ok := v.(ssa.Instruction)
	return !ok || !slices.ContainsFunc(loops, func(o int) bool { return !b.local(o) || b.sources[o].loop[ins.Block()] })
}

// larger returns the variable that a branch sets to the larger or smaller one of
// the values it compares, and the two edges that bring them.
func (b *laneBody) larger(at *ssa.If) (x *ssa.Phi, i, j int) {
	cond, _ := at.Cond.(*ssa.BinOp)
	if cond == nil || !comparison(cond.Op) || cond.Op == token.EQL || cond.Op == token.NEQ {
		return nil, 0, 0
	}
	for _, way := range at.Block().Succs {
		if len(way.Preds) != 1 || len(way.Succs) != 1 {
			continue
		}
		to := way.Succs[0]
		i, j := slices.Index(to.Preds, at.Block()), slices.Index(to.Preds, way)
		for _, ins := range to.Instrs {
			x, ok := ins.(*ssa.Phi)
			if !ok || i < 0 {
				break
			}
			if l, r := x.Edges[i], x.Edges[j]; cond.X == l && cond.Y == r || cond.X == r && cond.Y == l {
				return x, i, j
			}
		}
	}
	return nil, 0, 0
}

// partly reports whether what a loop or a branch reads from the lanes decides
// in some unfair way whether a store runs.
func (b *laneBody) partly(ins ssa.Instruction, addr, val ssa.Value, self func(ssa.Value) bool) bool {
	for header, body := range b.findLoops() {
		if body[ins.Block()] && b.stopsEarly(header) {
			return true
		}
	}
	for x := range b.deciding(ins.Block()) {
		k := b.value(x.Cond).kept
		if k.on && (k.fixed || !b.sumsAll(val, addr, self, b.loopsOf(k))) {
			return true
		}
	}
	return false
}

// deciding returns the branches that decide whether a block runs.
func (b *laneBody) deciding(at *ssa.BasicBlock) iter.Seq[*ssa.If] {
	return func(yield func(*ssa.If) bool) {
		for ; at != nil; at = at.Idom() {
			if len(at.Preds) == 1 {
				if x := endingIf(at.Preds[0]); x != nil && !yield(x) {
					return
				}
			}
		}
	}
}

// endingIf returns the branch at the end of a block, if it has one.
func endingIf(at *ssa.BasicBlock) *ssa.If {
	x, _ := at.Instrs[len(at.Instrs)-1].(*ssa.If)
	return x
}

// found reports whether a branch on what a loop read from a lane decides that a
// block runs, and one of the numbers tells which lane that was.
func (b *laneBody) found(at *ssa.BasicBlock, origins []int) bool {
	for x := range b.deciding(at) {
		if b.tells(x, origins) {
			return true
		}
	}
	return false
}

func (b *laneBody) tells(x *ssa.If, origins []int) bool {
	return slices.ContainsFunc(b.loopsOf(b.value(x.Cond).kept), func(o int) bool { return slices.Contains(origins, o) })
}

// outlives handles a value that goes to memory that a later step can read.
func (c *laneScan) outlives(f *laneFact, ins ssa.Instruction) {
	if c.holds(f).on {
		c.visits(position(ins))
	}
	c.spoil(f.origins, ins)
}

// update returns f without what it keeps if a store puts it back into the lanes
// that it comes from.
func (b *laneBody) update(ptr, f *laneFact) *laneFact {
	target := ptr.kept
	if !target.on {
		target = b.fixedLanes(ptr.vals)
	}
	if t := f.laneTaint; t.kept.on && t.kept.lanes&^target.lanes == 0 && target.on {
		t.kept = laneKept{}
		return b.taint(f, t)
	}
	return f
}

// fixedLanes tells which lanes the setup words at vals name, unless every
// worker finds its own or that of the other of two.
func (c *laneScan) fixedLanes(vals []int64) laneKept {
	l := c.indexed
	var lanes laneSet
	own, other := c.members != nil, c.members != nil && l.n == 2
	for i, addr := range vals {
		if addr <= 0 || addr >= int64(len(l.names)) {
			return laneKept{}
		}
		set := l.names[addr]
		if set == 0 || set == l.all {
			continue
		}
		lanes |= set
		own = own && set>>c.members[i]&1 != 0
		other = other && set == 1<<(1-c.members[i])
	}
	if lanes == 0 || own || other {
		return laneKept{}
	}
	c.reads = c.reads || !c.quiet
	return laneKept{on: true, fixed: true, lanes: lanes, form: "lane"}
}

// leadsToLanes reports whether a value of type t is data of a lane, or can refer
// to some.
func (c *laneScan) leadsToLanes(t types.Type) bool {
	t = c.canonical(t)
	if slices.Contains(c.laneTypes, t) {
		return true
	}
	if known, ok := c.leading[t]; ok {
		return known
	}
	c.leading[t] = false
	r := false
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		r = c.leadsToLanes(u.Elem())
	case *types.Slice:
		r = c.leadsToLanes(u.Elem())
	case *types.Array:
		r = c.leadsToLanes(u.Elem())
	case *types.Map:
		r = c.leadsToLanes(u.Elem())
	case *types.Struct:
		for i := range u.NumFields() {
			if _, basic := u.Field(i).Type().Underlying().(*types.Basic); !basic {
				r = r || c.leadsToLanes(u.Field(i).Type())
			}
		}
	}
	c.leading[t] = r
	return r
}

// role marks the registers that select a lane.
func (b *laneBody) role(x ssa.Value) {
	if _, ok := x.(*ssa.Const); ok || b.value(x).index {
		return
	}
	if i, ok := x.(*ssa.Parameter); ok {
		b.indexes[slices.Index(b.fn.Params, i)] = true
	}
	if _, ok := b.roles[x]; ok {
		return
	}
	if _, ok := b.f.slots[x]; !ok {
		return
	}
	b.roles[x] = b.value(x).inOrder()
	switch x := x.(type) {
	case *ssa.BinOp:
		b.role(x.X)
		b.role(x.Y)
	case *ssa.Convert:
		b.role(x.X)
	case *ssa.ChangeType:
		b.role(x.X)
	}
}

// selects records that a number picks a lane and returns what the lane's data
// keeps of that. All lanes together have n numbers.
func (b *laneBody) selects(ins ssa.Instruction, f *laneFact, n int64) laneKept {
	if !b.quiet {
		for _, o := range f.origins {
			b.sources[o].selected = true
		}
		if f.unclear() {
			b.visits(position(ins))
		}
	}
	if !f.inOrder() {
		return laneKept{}
	}
	loops, chosen, fixed := "", false, false
	for _, o := range f.origins {
		if src := b.sources[o]; src.loop != nil {
			loops = joinLoops(loops, fmt.Sprint(o))
			fixed = fixed || src.uneven || src.count != n
		} else if o != settled {
			chosen = true
		}
	}
	if loops == "" && chosen {
		return laneKept{} // the state names the lane
	}
	fixed = fixed || loops == ""
	b.reads = b.reads || !b.quiet
	return laneKept{on: true, fixed: fixed, form: unlike, loops: loops}
}

// through returns what data behind a pointer keeps.
func (b *laneBody) through(ins ssa.Instruction, x ssa.Value, step string) laneKept {
	ptr := b.value(x)
	if ptr.kept.on {
		return ptr.kept.then(step)
	}
	if ptr.vals != nil {
		return b.fixedLanes(ptr.vals).then(step)
	}
	if ptr.object == nil && ptr.ordered && len(ptr.origins) > 0 && b.leadsToLanes(x.Type().Underlying().(*types.Pointer).Elem()) {
		return b.selects(ins, ptr, everything)
	}
	return laneKept{}
}

// visit adds to the result f of an instruction how it depends on the position
// of a lane.
func (b *laneBody) visit(pc int, ins ssa.Instruction, f *laneFact) *laneFact {
	if f.index {
		return f
	}
	t := f.laneTaint
	switch x := ins.(type) {
	case *ssa.Alloc, *ssa.MakeSlice, *ssa.MakeMap, *ssa.MakeChan, *ssa.MakeClosure, *ssa.Store, *ssa.Extract, *ssa.Return, *ssa.Select:
		return f
	case *ssa.If:
		b.visitIf(x)
		return f
	case *ssa.MapUpdate:
		if b.holds(b.stored(b.value(x.Value), nil, x.Value, x)).on || b.found(x.Block(), b.value(x.Key).origins) {
			b.visits(position(x))
		}
		return f
	case *ssa.Phi:
		return b.visitPhi(x, f)
	case *ssa.FieldAddr:
		t.kept = b.through(ins, x.X, fmt.Sprint(".", x.Field))
		b.follow(x.X, &t)
	case *ssa.Field:
		if x := b.value(x.X); !t.kept.on {
			t.kept = x.kept.then(fmt.Sprint(".", ins.(*ssa.Field).Field))
			t.origins, t.vague = x.origins, x.vague
		}
	case *ssa.UnOp:
		switch {
		case x.Op == token.ARROW:
			return f
		case x.Op != token.MUL:
			t.kept = b.value(x.X).kept.then(x.Op.String())
			t.origins = b.value(x.X).origins
		case b.value(x.X).object == nil:
			ptr := b.value(x.X)
			t.kept = b.through(ins, x.X, "*")
			b.follow(x.X, &t)
			if n := width(x.Type()); b.fixedWords(ptr.vals, n) && !b.changes(x, ptr.vals) {
				t.origins = append([]int{settled}, t.origins...)
			}
		default:
			t.origins = depends(f, b.value(x.X)).origins
		}
	case *ssa.IndexAddr:
		t.kept = b.visitIndex(x, f)
		if base, _ := b.elements(x.X); base == nil || !t.kept.on {
			t.origins = b.value(x.Index).origins // the position tells the value
		}
	case *ssa.Slice:
		t.kept = b.value(x.X).kept.then("[:]")
	case *ssa.Lookup:
		return b.visitLookup(x, f)
	case *ssa.Next:
		return b.visitNext(x)
	case *ssa.BinOp:
		if f.vals != nil {
			return f
		}
		t = b.visitBinOp(x)
	case *ssa.MakeInterface:
		t = b.value(x.X).laneTaint
	case *ssa.Convert, *ssa.ChangeType:
		t = b.value(*ins.Operands(nil)[0]).laneTaint
		t.kept = t.kept.then(ins.(ssa.Value).Type().String())
	case ssa.CallInstruction:
		return b.visitCall(x, f)
	default:
		if _, ok := ins.(ssa.Value); !ok {
			return f
		}
		for _, op := range ins.Operands(nil) {
			if *op != nil && b.value(*op).kept.on {
				t.kept = t.kept.or(b.value(*op).kept).then(fmt.Sprintf("%T", ins))
			}
		}
	}
	return b.taint(f, t)
}

// follow lets a pointer in the data behind a pointer that a loop moves count as
// moved by the loop, as in a list.
func (b *laneBody) follow(x ssa.Value, t *laneTaint) {
	if ptr := b.value(x); ptr.object == nil && ptr.ordered && len(ptr.origins) > 0 {
		t.origins, t.ordered = ptr.origins, true
	}
}

func (b *laneBody) visitIndex(x *ssa.IndexAddr, f *laneFact) laneKept {
	coll, index := b.value(x.X), b.value(x.Index)
	kept := coll.kept.then("[]")
	elem := x.Type().Underlying().(*types.Pointer).Elem()
	base, n := b.elements(x.X)
	lanes, count := false, int64(b.indexed.n)
	switch {
	case base != nil:
		if count = n[0]; !same(n) || b.names(base[0], n[0]*width(elem)) != b.indexed.all {
			count = -2
		}
		for i, at := range base {
			set := b.names(at, n[i]*width(elem))
			lanes = lanes || set != 0 && (b.members == nil || set != 1<<b.members[i])
		}
	case coll.object == nil && !coll.null:
		lanes = b.leadsToLanes(elem)
	}
	if !lanes {
		return kept
	}
	var own laneKept
	switch {
	case f.vals != nil:
		own = b.fixedLanes(f.vals)
	case index.vals != nil:
		own = laneKept{on: true, fixed: true, form: unlike}
	default:
		b.role(x.Index)
		own = b.selects(x, index, count)
	}
	if !kept.on || !own.on {
		return laneKept{on: kept.on || own.on, fixed: kept.fixed || own.fixed, lanes: kept.lanes | own.lanes, form: kept.form + own.form, op: kept.op + own.op, loops: kept.loops + own.loops}
	}
	return kept.or(own)
}

// names returns the lanes that the n setup words at addr name.
func (c *laneScan) names(addr, n int64) laneSet {
	var set laneSet
	for at := max(addr, 0); at < min(addr+n, int64(len(c.indexed.names))); at++ {
		set |= c.indexed.names[at]
	}
	return set
}

// everything is the count of a loop that visits all of a map or list.
const everything = -3

func (b *laneBody) visitLookup(x *ssa.Lookup, f *laneFact) *laneFact {
	m, ok := x.X.Type().Underlying().(*types.Map)
	key := b.value(x.Index)
	if !ok || !b.leadsToLanes(m.Elem()) {
		t := f.laneTaint
		t.origins = key.origins
		return b.taint(f, t)
	}
	var t laneTaint
	c, fixed := x.Index.(*ssa.Const)
	if at := b.value(x.X).vals; fixed && at != nil && same(at) && at[0] < b.fixedEnd && c.Value != nil {
		entries := b.values[b.load(at[0])]
		for i := 0; i+1 < len(entries); i += 2 {
			if entries[i] == b.constant(c) && width(m.Elem()) == 1 {
				t.kept = b.fixedLanes(slices.Repeat(entries[i+1:i+2], b.width()))
			}
		}
	} else if fixed || key.inOrder() {
		t.kept = b.selects(x, key, int64(b.indexed.n))
		t.origins = key.origins // of a map that may hold no lanes
	}
	f = b.taint(f, t)
	if x.CommaOk {
		return b.structured([]lanePart{{0, f}})
	}
	return f
}

func (b *laneBody) visitNext(x *ssa.Next) *laneFact {
	if x.IsString {
		return b.clean
	}
	m := x.Iter.(*ssa.Range).X.Type().Underlying().(*types.Map)
	loop := b.innermost(x.Block())
	if loop == nil {
		return b.clean
	}
	pos := b.fact(laneFact{laneTaint: laneTaint{origins: []int{b.counter(loop)}, ordered: true}})
	value := pos
	if b.leadsToLanes(m.Elem()) {
		t := pos.laneTaint
		t.kept = b.selects(x, pos, everything)
		value = b.taint(pos, t)
	}
	return b.structured([]lanePart{{1, pos}, {2, value}})
}

func (b *laneBody) visitBinOp(x *ssa.BinOp) laneTaint {
	l, r := b.value(x.X), b.value(x.Y)
	var t laneTaint
	alike := !isText(x.X.Type()) || comparison(x.Op)
	switch x.Op {
	case token.ADD, token.MUL, token.AND, token.OR, token.XOR:
	case token.EQL, token.NEQ:
		alike = b.indexed.n == 2 && l.kept.op == "" && r.kept.op == ""
	default:
		alike = false
	}
	if comparison(x.Op) {
		if j := b.others(x); j != nil {
			// Like something that the loop reads from a lane.
			t.kept = b.selects(x, j, int64(b.indexed.n))
			return t
		}
		t.origins = depends(l, r).origins
	} else {
		t = depends(l, r)
		if b.indexed.n > 2 {
			// Workers i and i+1 are not any two workers.
			b.spoil(t.origins, x)
		}
	}
	operand := func(o ssa.Value) string {
		if c, ok := o.(*ssa.Const); ok {
			return c.String()
		}
		return unlike
	}
	switch {
	case !l.kept.on && !r.kept.on:
	case !r.kept.on && (!alike || operand(x.Y) != unlike):
		t.kept = l.kept.then(x.Op.String() + operand(x.Y))
	case !l.kept.on && (!alike || operand(x.X) != unlike):
		t.kept = r.kept.then(operand(x.X) + x.Op.String())
	case !alike:
		t.kept = l.kept.or(r.kept)
		t.kept.form, t.kept.op = unlike, ""
	default:
		t.kept = b.combine(l.kept, r.kept, x.Op.String())
	}
	switch {
	case comparison(x.Op) && (b.holds(l).on && assembled(x.X) || b.holds(r).on && assembled(x.Y)),
		b.positioned(x, l, x.Y, r), b.positioned(x, r, x.X, l):
		t.kept = uneven
	}
	return t
}

// positioned reports whether x combines data that a loop read from a lane with
// the number other that depends on the position of the lane, such as the counter
// of the loop. The running value that a loop adds to or finds the largest with
// is no such number.
func (b *laneBody) positioned(x *ssa.BinOp, data *laneFact, other ssa.Value, f *laneFact) bool {
	if f.kept.on || !slices.ContainsFunc(b.loopsOf(data.kept), func(o int) bool { return slices.Contains(f.origins, o) }) {
		return false
	}
	phi, ok := plain(other).(*ssa.Phi)
	if !ok || b.findLoops()[phi.Block()] == nil || b.steps(phi) {
		return true
	}
	return comparison(x.Op) && !slices.ContainsFunc(uses(x), func(ins ssa.Instruction) bool {
		at, ok := ins.(*ssa.If)
		if !ok {
			return false
		}
		largest, _, _ := b.larger(at)
		return largest != nil
	})
}

// steps reports whether a loop changes x by the same amount each time.
func (b *laneBody) steps(x *ssa.Phi) bool {
	body := b.findLoops()[x.Block()]
	for i, p := range x.Block().Preds {
		if !body[p] {
			continue
		}
		add, ok := x.Edges[i].(*ssa.BinOp)
		if !ok || add.X != x {
			return false
		}
		if _, ok := add.Y.(*ssa.Const); !ok {
			return false
		}
	}
	return true
}

// plain returns the number that x converts.
func plain(x ssa.Value) ssa.Value {
	for {
		switch v := x.(type) {
		case *ssa.Convert:
			x = v.X
		case *ssa.ChangeType:
			x = v.X
		default:
			return x
		}
	}
}

// assembled reports whether x is a struct or array that the function built in a
// variable, which can hold the number of a loop next to what it read.
func assembled(x ssa.Value) bool {
	switch x.Type().Underlying().(type) {
	case *types.Array, *types.Struct:
		load, ok := x.(*ssa.UnOp)
		if !ok {
			return false
		}
		_, ok = load.X.(*ssa.Alloc)
		return ok
	}
	return false
}

func (b *laneBody) visitCall(x ssa.CallInstruction, f *laneFact) *laneFact {
	com := x.Common()
	if _, ok := x.(*ssa.Defer); ok {
		for _, v := range append([]ssa.Value{com.Value}, com.Args...) {
			if b.holds(b.value(v)).on {
				b.holding = x
			}
		}
		return f
	}
	builtin, _ := com.Value.(*ssa.Builtin)
	fn, _ := b.callee(com)
	name := intrinsic(fn)
	t := f.laneTaint
	switch {
	case builtin != nil && builtin.Name() == "recover":
		if !b.quiet {
			b.recovers = position(x)
		}
		return f
	case builtin == nil && name == "":
		return f
	case name == "schedtest.Actor.Choose" || name == "schedtest.Actor.ChooseNamed":
		o := b.origin(fmt.Sprintf("%p %s", b.fn, x.(*ssa.Call).Name()))
		if !b.quiet {
			b.sources[o].choice = true
			if n := b.value(com.Args[2]).vals; name == "schedtest.Actor.Choose" && n != nil && n[0] != int64(b.indexed.n) {
				b.spoil([]int{o}, x)
			}
		}
		t.origins = []int{o}
		return b.taint(f, t)
	case name == "schedtest.Actor.Index":
		if vals := b.value(com.Args[0]).vals; vals != nil {
			return b.number(vals[0] - 1)
		}
		// The number names a lane like the actor does.
		t.kept = laneKept{on: true, fixed: true, form: unlike}
		return b.taint(f, t)
	case assertion(name):
		return f
	}
	stops := name != "" && canPark(name)
	measures := builtin != nil && (builtin.Name() == "len" || builtin.Name() == "cap")
	for _, v := range com.Args {
		k := b.holds(b.value(v))
		if measures {
			k = b.value(v).kept // what the elements hold does not matter
		}
		if !k.on {
			continue
		}
		if name != "" && !stops && k.fixed && intrinsicUses(name)&invisible == 0 {
			b.visits(position(x))
		}
		t.kept = t.kept.or(k).then("call")
	}
	if measures && f.vals == nil {
		t.ordered, t.origins = true, []int{settled}
	}
	return b.taint(f, t)
}

// selected marks the arguments that a call uses to select a lane.
func (b *laneBody) selected(r *laneCall, args []ssa.Value) {
	for i, v := range args {
		if r.indexes[i] {
			b.role(v)
		}
	}
}

func (b *laneBody) visitPhi(x *ssa.Phi, f *laneFact) *laneFact {
	if f == nil {
		return nil
	}
	t := f.laneTaint
	header := x.Block()
	if b.findLoops()[header] == nil {
		if k := b.branches(header); k.on {
			t.kept = t.kept.or(k)
		}
		for i, p := range header.Preds {
			at, e := endingIf(p), b.value(x.Edges[i])
			if !b.sameEdges(x) && (b.found(p, e.origins) || at != nil && b.tells(at, e.origins)) {
				t.kept = uneven
			}
		}
		if t.kept == f.kept {
			return f
		}
		return b.taint(f, t)
	}
	o := b.counter(header)
	t.ordered = f.inOrder()
	t.origins = append(slices.Clone(t.origins), o)
	slices.Sort(t.origins)
	t.origins = slices.Compact(t.origins)
	if f.unclear() {
		t.vague = true
	}
	loops := slices.DeleteFunc(strings.Fields(t.kept.loops), func(l string) bool { return l == fmt.Sprint(o) })
	t.kept.loops = strings.Join(loops, " ")
	self := func(v ssa.Value) bool { return v == x }
	if t.kept.on && !t.kept.fixed && len(loops) == 0 {
		t.kept = laneKept{}
		if _, ok := b.sums(x, self, []int{o}); !ok {
			t.kept = uneven
		}
	}
	if !t.kept.on && usedOutside(x, b.loops[header]) && b.readsLanes(header) {
		if _, ok := b.sums(x, self, []int{o}); !ok || b.stopsEarly(header) || !b.namesLane(x) && b.hasFavorite(header) {
			t.kept = uneven
		}
	}
	next := *f
	next.laneTaint = t
	if hasInfo(x.Type(), types.IsInteger) {
		next.vals = nil // the counter does not keep its first value
	}
	return b.fact(next)
}

// visitIf notes branches that treat the numbers of a loop in different ways. A
// worker is one of the lanes, so it cannot treat one position differently, even
// within a step.
func (b *laneBody) visitIf(x *ssa.If) {
	if b.quiet {
		return
	}
	if k := b.value(x.Cond).kept; b.members != nil && k.on && k.fixed {
		at := ssa.Instruction(x)
		if cond, ok := x.Cond.(ssa.Instruction); ok {
			at = cond // a branch has no position
		}
		b.visits(position(at))
	}
	header := -1
	if b.findLoops()[x.Block()] != nil {
		header = b.counter(x.Block())
	}
	for at := range b.findLoops() {
		// A loop that stops for another reason than a lane skips some, and
		// so does one that stops at the worker's own lane.
		if o := b.counter(at); !b.sources[o].uneven {
			for from := range b.exits(at) {
				if end := endingIf(from); end == nil || !b.value(end.Cond).kept.on || b.stopsAtOwn(at, end.Cond) {
					b.sources[o].uneven, b.grew = true, true
				}
			}
		}
	}
	for _, o := range b.value(x.Cond).origins {
		src := &b.sources[o]
		if src.loop == nil || src.uneven || o == header {
			continue
		}
		if picks, _, _ := b.larger(x); picks != nil || b.singles(x.Cond) || b.local(o) && !src.loop[x.Block()] {
			continue
		}
		src.uneven, b.grew = true, true
	}
}

// stopsAtOwn reports whether a loop can end because it got to the worker's own
// lane.
func (b *laneBody) stopsAtOwn(header *ssa.BasicBlock, cond ssa.Value) bool {
	for not, ok := cond.(*ssa.UnOp); ok && not.Op == token.NOT; not, ok = cond.(*ssa.UnOp) {
		cond = not.X
	}
	if x, ok := cond.(*ssa.BinOp); ok && !hasInfo(x.X.Type(), types.IsBoolean) {
		return b.others(x) != nil
	}
	for at := range b.findLoops()[header] {
		for _, ins := range at.Instrs {
			if x, ok := ins.(*ssa.BinOp); ok && b.others(x) != nil {
				return true
			}
		}
	}
	return false
}

// singles reports whether a condition compares a counter with a number from the
// state, which can only name a lane.
func (b *laneBody) singles(x ssa.Value) bool {
	cond, ok := x.(*ssa.BinOp)
	return ok && (cond.Op == token.EQL || cond.Op == token.NEQ) && (!b.value(cond.X).inOrder() || !b.value(cond.Y).inOrder())
}

// readsLanes reports whether what a loop read from a lane decides what it does.
func (b *laneBody) readsLanes(header *ssa.BasicBlock) bool {
	for at := range b.findLoops()[header] {
		if x := endingIf(at); x != nil && at != header && b.value(x.Cond).kept.on {
			return true
		}
	}
	return false
}

// namesLane reports whether v points to a lane.
func (b *laneBody) namesLane(v ssa.Value) bool {
	ptr, ok := v.Type().Underlying().(*types.Pointer)
	return ok && b.leadsToLanes(ptr.Elem())
}

// hasFavorite reports whether a loop treats what it read from a lane differently
// by the position of the lane.
func (b *laneBody) hasFavorite(header *ssa.BasicBlock) bool {
	for at := range b.findLoops()[header] {
		if x := endingIf(at); x != nil && at != header && b.value(x.Cond).kept.fixed {
			return true
		}
	}
	return false
}

// stopsEarly reports whether a loop can end before its first block decides so,
// because of what it read from a lane.
func (b *laneBody) stopsEarly(header *ssa.BasicBlock) bool {
	for at := range b.exits(header) {
		if x := endingIf(at); x != nil && b.value(x.Cond).kept.on {
			return true
		}
	}
	return false
}

// exits returns the blocks apart from the first one that leave a loop, other
// than to panic.
func (b *laneBody) exits(header *ssa.BasicBlock) iter.Seq[*ssa.BasicBlock] {
	body := b.findLoops()[header]
	return func(yield func(*ssa.BasicBlock) bool) {
		for at := range body {
			for _, to := range at.Succs {
				if _, dies := to.Instrs[len(to.Instrs)-1].(*ssa.Panic); at != header && !body[to] && !dies && !yield(at) {
					return
				}
			}
		}
	}
}

func usedOutside(x ssa.Value, body map[*ssa.BasicBlock]bool) bool {
	return slices.ContainsFunc(uses(x), func(ins ssa.Instruction) bool { return !body[ins.Block()] })
}

func (b *laneBody) sameEdges(x *ssa.Phi) bool {
	return !slices.ContainsFunc(x.Edges, func(e ssa.Value) bool { return e != x.Edges[0] })
}

// branches returns what decides between the ways into a block.
func (b *laneBody) branches(to *ssa.BasicBlock) laneKept {
	var kept laneKept
	from := to.Idom()
	seen := map[*ssa.BasicBlock]bool{to: true}
	var walk func(*ssa.BasicBlock)
	walk = func(at *ssa.BasicBlock) {
		if at == nil || seen[at] {
			return
		}
		seen[at] = true
		if k := b.condition(at); k.on {
			kept = kept.or(k)
		}
		if at != from {
			for _, p := range at.Preds {
				walk(p)
			}
		}
	}
	for _, p := range to.Preds {
		walk(p)
	}
	return kept
}

// condition returns what the branch at the end of a block keeps from lanes at
// fixed positions.
func (b *laneBody) condition(at *ssa.BasicBlock) laneKept {
	if len(at.Instrs) > 0 {
		if x, ok := at.Instrs[len(at.Instrs)-1].(*ssa.If); ok {
			if k := b.value(x.Cond).kept; k.on && k.fixed {
				return k
			}
		}
	}
	return laneKept{}
}

// visitResult adds what decides between several results.
func (b *laneBody) visitResult(x *ssa.Return, f *laneFact) *laneFact {
	returns := 0
	var kept laneKept
	for _, at := range b.fn.Blocks {
		if k := b.condition(at); k.on {
			kept = kept.or(k)
		}
		if cond, ok := at.Instrs[len(at.Instrs)-1].(*ssa.If); ok && b.tells(cond, f.origins) {
			kept = uneven
		}
		if _, ok := at.Instrs[len(at.Instrs)-1].(*ssa.Return); ok {
			returns++
		}
	}
	if len(x.Results) == 0 || f.index {
		return f
	}
	t := f.laneTaint
	if returns >= 2 && kept.on {
		t.kept = t.kept.or(kept)
	}
	// Whether a loop is over tells nothing about its counter.
	t.origins = nil
	for _, o := range f.origins {
		if !b.local(o) {
			t.origins = append(t.origins, o)
		}
	}
	if len(t.origins) < len(f.origins) {
		t.ordered = false
	}
	return b.taint(f, t)
}

// local reports whether a loop of the function itself counts the origin.
func (b *laneBody) local(o int) bool {
	for header := range b.sources[o].loop {
		return header.Parent() == b.fn
	}
	return false
}

// findLoops returns the blocks of each loop by its first block.
func (b *laneBody) findLoops() map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool {
	if b.loops != nil {
		return b.loops
	}
	b.loops = map[*ssa.BasicBlock]map[*ssa.BasicBlock]bool{}
	for _, from := range b.fn.Blocks {
		for _, header := range from.Succs {
			if !header.Dominates(from) {
				continue
			}
			body := b.loops[header]
			if body == nil {
				body = map[*ssa.BasicBlock]bool{header: true}
				b.loops[header] = body
			}
			work := []*ssa.BasicBlock{from}
			for len(work) > 0 {
				at := work[len(work)-1]
				work = work[:len(work)-1]
				if !body[at] {
					body[at] = true
					work = append(work, at.Preds...)
				}
			}
		}
	}
	return b.loops
}

func (b *laneBody) innermost(at *ssa.BasicBlock) *ssa.BasicBlock {
	var best *ssa.BasicBlock
	for header, body := range b.findLoops() {
		if body[at] && (best == nil || len(body) < len(b.loops[best])) {
			best = header
		}
	}
	return best
}

// counter returns the origin of the numbers that a loop counts.
func (b *laneBody) counter(header *ssa.BasicBlock) int {
	o, ok := b.counters[header]
	if !ok {
		n := b.counts(header)
		o = b.origin(fmt.Sprintf("%p %d %d", b.fn, header.Index, n))
		b.counters[header] = o
		b.sources[o].loop, b.sources[o].count = b.findLoops()[header], n
	}
	return o
}

// counts returns how many numbers a loop goes through one by one from 0, or -1
// if it does something else.
func (b *laneBody) counts(header *ssa.BasicBlock) int64 {
	body := b.findLoops()[header]
	test, ok := header.Instrs[len(header.Instrs)-1].(*ssa.If)
	if !ok || body[header.Succs[1]] {
		return -1
	}
	if next, ok := test.Cond.(*ssa.Extract); ok {
		if _, ok := next.Tuple.(*ssa.Next); ok {
			return everything
		}
	}
	cond, ok := test.Cond.(*ssa.BinOp)
	if !ok || cond.Op != token.LSS {
		return -1
	}
	next := func(v ssa.Value, phi *ssa.Phi) bool {
		add, ok := v.(*ssa.BinOp)
		return ok && add.Op == token.ADD && add.X == phi && same(b.value(add.Y).vals) && b.value(add.Y).vals[0] == 1
	}
	first := int64(0)
	phi, ok := cond.X.(*ssa.Phi)
	if add, isAdd := cond.X.(*ssa.BinOp); isAdd {
		first = -1
		if phi, ok = add.X.(*ssa.Phi); ok && !next(add, phi) {
			return -1
		}
	}
	if !ok || phi.Block() != header {
		return -1
	}
	for i, p := range header.Preds {
		if c, ok := phi.Edges[i].(*ssa.Const); body[p] && !next(phi.Edges[i], phi) || !body[p] && (!ok || c.Int64() != first) {
			return -1
		}
	}
	return b.fixedNumber(cond.Y)
}

// fixedNumber returns a number that setup fixed, or -2.
func (b *laneBody) fixedNumber(x ssa.Value) int64 {
	vals := b.value(x).vals
	if load, ok := x.(*ssa.UnOp); ok && load.Op == token.MUL && vals == nil {
		if ptr := b.value(load.X).vals; b.fixedWords(ptr, 1) && !b.changes(load, ptr) {
			for _, addr := range ptr {
				vals = append(vals, b.load(addr))
			}
		}
	}
	if !same(vals) {
		return -2
	}
	return vals[0]
}

// finish checks what is still in use at the scheduling points of the body.
func (b *laneBody) finish() {
	if b.quiet {
		return
	}
	regs := b.indexed.indexes
	for v := range b.roles {
		if i := b.f.slots[v]; !slices.Contains(regs[b.f.fn], i) {
			regs[b.f.fn] = append(regs[b.f.fn], i)
		}
	}
	if b.holding != nil && len(b.stops) > 0 {
		b.visits(position(b.holding))
	}
	for _, pc := range b.stops {
		ins := b.f.code[pc]
		for header, body := range b.findLoops() {
			if o := &b.sources[b.counter(header)]; body[ins.Block()] && o.bad == "" {
				o.bad = position(ins)
			}
		}
		for v, i := range b.f.slots {
			f := b.env[v]
			if f == nil || b.f.live[pc][i/64]>>(i%64)&1 == 0 {
				continue
			}
			if b.holds(f).on || b.roles[v] {
				b.visits(position(ins))
			}
			if f.object != nil {
				for _, cell := range f.object.cells {
					b.spoil(cell.origins, ins)
				}
			}
		}
	}
}

// canPark reports whether an actor can suspend in a modeled call.
func canPark(name string) bool {
	for _, prefix := range []string{"sync.", "atomic.", "context.", "runtime.", "time.Sleep", "time.Timer.", "time.Ticker.", "libmodel.yield", "libmodel.cond", "schedtest.Actor."} {
		if strings.HasPrefix(name, prefix) {
			return name != "schedtest.Actor.Index" && !assertion(name)
		}
	}
	return false
}

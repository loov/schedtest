package schedtest

import (
	"go/constant"
	"go/token"
	"go/types"
	"slices"

	"github.com/loov/schedtest/internal/compiler/flow"
	"golang.org/x/tools/go/ssa"
)

func (c *laneScan) code(fn *ssa.Function) *flow.Control {
	if s := c.codes[fn]; s != nil {
		return s
	}
	s := flow.AnalyzeControl(fn, func(callee *ssa.Function) bool {
		return intrinsicOf(callee).has(asserts)
	})
	c.codes[fn] = s
	return s
}

// laneLoop is a loop that goes through the numbers of all lanes.
type laneLoop struct {
	*laneBody
	flow.CountedLoop
	// varies holds what an iteration computes from an earlier one or from its
	// number. Everything else depends only on the lane it selects.
	varies map[ssa.Value]bool
	folds  map[*ssa.If]bool // branches on a running value that a fold needs
	stores []*ssa.Store     // to variables outside the loop
	lanes  bool             // the loop changes the lanes it selects
}

// counts recognizes the loop that visits each lane in turn.
func (b *laneBody) counts(l *flow.Loop) *laneLoop {
	loop, ok := l.Count(b.indexed.n, b.fixedNumber)
	if !ok {
		return nil
	}
	return &laneLoop{
		laneBody:    b,
		CountedLoop: loop,
		varies:      map[ssa.Value]bool{},
		folds:       map[*ssa.If]bool{},
	}
}

// fixedNumber returns a number that setup fixed, or -1.
func (b *laneBody) fixedNumber(x ssa.Value) int64 {
	vals := b.value(x).Values
	if load, ok := x.(*ssa.UnOp); ok && load.Op == token.MUL && vals == nil {
		if ptr := b.value(load.X).Values; b.fixedWords(ptr, 1) && !b.changes(ptr, 1) {
			for _, addr := range ptr {
				vals = append(vals, b.load(addr))
			}
		}
	}
	if op, ok := x.(*ssa.BinOp); ok && vals == nil && !comparison(op.Op) {
		if l, r := b.fixedNumber(op.X), b.fixedNumber(op.Y); l >= 0 && r >= 0 {
			vals, _ = calculate(op.Op, []int64{l}, []int64{r}, op.Type())
		}
	}
	if !same(vals) {
		return -1
	}
	return vals[0]
}

// plain returns the number that a conversion starts from.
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

// counting returns the loop over all lanes that has x as its counter, seen from
// inside of it.
func (b *laneBody) counting(x ssa.Value, from *ssa.BasicBlock) *laneLoop {
	x = plain(x)
	for _, nest := range b.code(b.fn).Loops {
		if nest.Body[from] {
			if l := b.counts(nest); l != nil && l.Counter == x {
				return l
			}
		}
	}
	return nil
}

// lanePath is a pointer into the lane that a choice, a loop or the index of the
// worker selects.
type lanePath struct {
	loop  *laneLoop // if one does
	addrs []int64   // of each lane, if setup fixed them
}

// path returns how x selects a lane, or nil.
func (b *laneBody) path(x ssa.Value) *lanePath {
	var p *lanePath
	at := int64(0)
	elem, ok := x.Type().Underlying().(*types.Pointer)
	if !ok {
		return nil
	}
	if vals := b.value(x).Values; vals != nil {
		if len(b.members) < b.indexed.n || slices.ContainsFunc(b.members, func(i int) bool {
			return b.names(vals[slices.Index(b.members, i)], width(elem.Elem())) != 1<<i
		}) {
			return nil
		}
		p = &lanePath{addrs: make([]int64, len(vals))}
		for k, i := range b.members {
			p.addrs[i] = vals[k]
		}
		return p
	}
	switch x := x.(type) {
	case *ssa.FieldAddr:
		p = b.path(x.X)
		at = offset(x.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct), x.Field)
	case *ssa.IndexAddr:
		size := width(x.Type().Underlying().(*types.Pointer).Elem())
		if base, n := b.elements(x.X); base != nil && b.table(base, n, size) {
			p = &lanePath{loop: b.counting(x.Index, x.Block())}
			if p.loop == nil && b.value(x.Index).Choice == 0 {
				return nil
			}
			for i := range n[0] {
				p.addrs = append(p.addrs, base[0]+i*size)
			}
			return p
		}
		if _, array := x.X.Type().Underlying().(*types.Pointer); !array {
			return nil
		}
		if p = b.path(x.X); p != nil {
			if vals := b.value(x.Index).Values; same(vals) {
				at = vals[0] * size
			} else {
				p.addrs = nil
			}
		}
	case *ssa.UnOp:
		// Follow a pointer that always leads to data of the same lane.
		if x.Op != token.MUL {
			return nil
		}
		p = b.path(x.X)
		if p == nil || p.addrs == nil || b.changes(p.addrs, 1) {
			return nil
		}
		for i, addr := range p.addrs {
			to := b.load(addr)
			set := b.names(addr, 1)
			if set == 0 || set&(set-1) != 0 || to <= 0 || to >= b.fixedEnd || b.names(to, width(elem.Elem())) != set {
				return nil
			}
			p.addrs[i] = to
		}
	}
	if p != nil {
		for i := range p.addrs {
			p.addrs[i] += at
		}
	}
	return p
}

// selects reports whether x is the lane that a loop selects from a table.
func (l *laneLoop) selects(x *ssa.IndexAddr) bool {
	base, n := l.elements(x.X)
	return base != nil && l.table(base, n, width(x.Type().Underlying().(*types.Pointer).Elem())) && l.counting(x.Index, x.Block()) != nil
}

// inLoop reports whether the loop selects the lane that x points into.
func (l *laneLoop) inLoop(x ssa.Value) bool {
	p := l.path(x)
	return p != nil && p.loop != nil && p.loop.Loop == l.Loop
}

// lane reports whether this or another loop selects the lane that x points into.
func (l *laneLoop) lane(x ssa.Value) bool {
	p := l.path(x)
	return p != nil && p.loop != nil
}

// local returns the variable that x points into if every iteration makes its
// own.
func (l *laneLoop) local(x ssa.Value) ssa.Value {
	switch x := x.(type) {
	case *ssa.FieldAddr:
		return l.local(x.X)
	case *ssa.IndexAddr:
		return l.local(x.X)
	case *ssa.Slice:
		return l.local(x.X)
	case *ssa.Alloc:
		if l.Body[x.Block()] {
			return x
		}
	}
	return nil
}

// others returns the loop over all lanes whose counter x compares with the lane
// of the worker, to treat its own lane differently from the others.
func (b *laneBody) others(x *ssa.BinOp) *laneLoop {
	if x.Op != token.EQL && x.Op != token.NEQ || b.members == nil {
		return nil
	}
	own := func(v ssa.Value) bool {
		f := b.value(v)
		return f.Index && slices.EqualFunc(f.Values, b.members, func(v int64, i int) bool { return v == int64(i) })
	}
	for _, way := range [][2]ssa.Value{{x.X, x.Y}, {x.Y, x.X}} {
		if l := b.counting(way[1], x.Block()); l != nil && own(way[0]) {
			return l
		}
	}
	return nil
}

// pair returns two loops over all lanes, one inside the other, if x compares
// their counters. The inner one then treats the lane of the outer one
// differently from the others, and the outer one treats all alike.
func (b *laneBody) pair(x *ssa.BinOp) []*laneLoop {
	if x.Op != token.EQL && x.Op != token.NEQ {
		return nil
	}
	l, r := b.counting(x.X, x.Block()), b.counting(x.Y, x.Block())
	if l == nil || r == nil {
		return nil
	}
	return []*laneLoop{l, r}
}

// check returns an instruction that keeps the loop from treating all lanes
// alike, or nil. The loop may
//
//   - change the lane that an iteration selects, from nothing but that lane,
//   - fold the lanes into variables, see laneFold,
//   - end the run if a lane has some property, or
//   - do none of these and leave early if a lane has some property.
//
// It takes no step, and nothing else that it computes is used after it.
func (l *laneLoop) check() ssa.Instruction {
	code := l.code(l.fn)
	var live []*ssa.BasicBlock
	for _, at := range l.fn.Blocks {
		if !l.Body[at] || code.Dies[at] {
			continue
		}
		live = append(live, at)
		for _, ins := range at.Instrs {
			if x, ok := ins.(*ssa.Store); !ok || l.local(x.Addr) != nil {
				continue
			} else if l.inLoop(x.Addr) {
				l.lanes = true
			} else {
				l.stores = append(l.stores, x)
			}
		}
	}
	l.spread()
	for _, pc := range l.laneBody.stops {
		if ins := l.f.code[pc]; l.Body[ins.Block()] {
			return ins
		}
	}
	changes := l.lanes || len(l.stores) > 0
	for _, ins := range l.Header.Instrs {
		if x, ok := ins.(*ssa.Phi); ok && x != l.Phi {
			if changes = true; !l.foldsPhi(x) {
				return ins
			}
		}
	}
	for _, x := range l.stores {
		if !l.foldsMemory(x) {
			return x
		}
	}
	var early *ssa.BasicBlock
	for _, at := range live {
		for _, to := range at.Succs {
			switch {
			case at == l.Test || l.Body[to] && !code.Dies[to]:
			case code.Dies[to]:
				if changes = true; l.varies[flow.EndingIf(at).Cond] || l.decided(at, nil) {
					return flow.EndingIf(at)
				}
			case early != nil && (early != to || chooses(to)) || at.Succs[0] == at.Succs[1]:
				return flow.EndingIf(at)
			default:
				early = to
			}
		}
	}
	if early != nil && changes {
		return early.Instrs[0]
	}
	for _, at := range live {
		for _, ins := range at.Instrs {
			if !l.allows(ins, early != nil) {
				return ins
			}
			v, ok := ins.(ssa.Value)
			if !ok || l.Result(v) {
				continue
			}
			for _, use := range flow.Uses(v) {
				if to := use.Block(); !l.Body[to] && !code.Dies[to] {
					return use
				}
			}
		}
	}
	return nil
}

// chooses reports whether a block gets values that depend on where control came
// from.
func chooses(at *ssa.BasicBlock) bool {
	_, ok := at.Instrs[0].(*ssa.Phi)
	return ok
}

// allows reports whether the loop may contain an instruction.
func (l *laneLoop) allows(ins ssa.Instruction, early bool) bool {
	varies := slices.ContainsFunc(operandsOf(ins), func(v ssa.Value) bool { return l.varies[v] })
	// steady tells that an iteration runs it, with these operands, because of
	// its lane alone.
	steady := !varies && !l.decided(ins.Block(), nil)
	if !l.settled(ins) {
		return false
	}
	switch x := ins.(type) {
	case *ssa.Store:
		return steady || !l.failing[ins] && (l.local(x.Addr) != nil || slices.Contains(l.stores, x))
	case *ssa.If:
		return !varies || x.Block() == l.Test || l.folds[x]
	case *ssa.IndexAddr:
		_, constant := x.Index.(*ssa.Const)
		_, array := x.X.Type().Underlying().(*types.Pointer)
		return l.selects(x) && !l.varies[x.X] || constant && array || steady && !early
	case *ssa.UnOp:
		if l.failing[ins] && (!steady || early) {
			return false // the pointer can be nil
		}
		if x.Op != token.MUL || l.local(x.X) != nil || l.memory(x.X) || l.inLoop(x.X) {
			return true
		}
		f := l.value(x.X)
		return l.lane(x.X) || f.Object != nil || f.Values != nil || steady && !early
	case *ssa.Call:
		if _, ok := x.Call.Value.(*ssa.Builtin); ok {
			return !l.acting[ins]
		}
		fn, _ := l.callee(&x.Call)
		return !l.acting[ins] && (l.pure(intrinsicOf(fn)) && !l.failing[ins] || steady && !l.lanes && len(l.stores) == 0 && (!early || !l.failing[ins]))
	case *ssa.Range, *ssa.Next:
		return false
	}
	return !l.acting[ins] && (!l.failing[ins] || steady && !early)
}

// decided reports whether a branch on something that varies decides if a block
// runs or, given the block after it, if control goes there from it.
func (l *laneLoop) decided(at, to *ssa.BasicBlock) bool {
	found := false
	l.code(l.fn).Deciders(at, to, func(x *ssa.If) {
		found = found || l.Body[x.Block()] && x.Block() != l.Test && l.varies[x.Cond]
	})
	return found
}

// memory reports whether x points to a variable that the loop changes.
func (l *laneLoop) memory(x ssa.Value) bool {
	return slices.ContainsFunc(l.stores, func(s *ssa.Store) bool { return l.sameVariable(s.Addr, x) })
}

// sameVariable reports whether two addresses are known to be the same word.
func (b *laneBody) sameVariable(x, y ssa.Value) bool {
	f, g := b.value(x), b.value(y)
	return types.Identical(x.Type(), y.Type()) && width(x.Type().Underlying().(*types.Pointer).Elem()) == 1 &&
		(f.Object != nil && f.Object == g.Object && f.Offset >= 0 && f.Offset == g.Offset || f.Values != nil && slices.Equal(f.Values, g.Values))
}

// spread finds everything that varies.
func (l *laneLoop) spread() {
	for changed := true; changed; {
		changed = false
		mark := func(v ssa.Value) {
			changed = changed || !l.varies[v]
			l.varies[v] = true
		}
		for at := range l.Body {
			for _, ins := range at.Instrs {
				reads, _ := l.memoryReads(ins)
				varies := slices.ContainsFunc(operandsOf(ins), func(v ssa.Value) bool { return l.varies[v] }) || slices.ContainsFunc(reads, l.memory)
				switch x := ins.(type) {
				case *ssa.Store:
					if v := l.local(x.Addr); v != nil && (varies || l.decided(at, nil)) {
						mark(v)
					}
					continue
				case *ssa.Phi:
					varies = at == l.Header
					for i, p := range at.Preds {
						varies = varies || !l.code(l.fn).Dies[p] && (l.varies[x.Edges[i]] || l.decided(p, at))
					}
				case *ssa.IndexAddr:
					// The number of an iteration selects its lane, and only in a
					// table of the lanes.
					if l.selects(x) && l.inLoop(x) {
						varies = l.varies[x.X]
					}
				case *ssa.BinOp:
					if in := l.others(x); in != nil && in.Loop == l.Loop {
						varies = false
					}
					if slices.ContainsFunc(l.pair(x), func(in *laneLoop) bool { return in.Loop == l.Loop }) {
						varies = false
					}
				}
				if v, ok := ins.(ssa.Value); ok && varies {
					mark(v)
				}
			}
		}
	}
}

// laneFold is a loop over all lanes that combines them into one variable in a
// way that does not depend on their order. Every iteration treats the running
// value x in the same way, where t stands for something it computes from the
// lane it selects alone:
//
//	x = x op t              for + - * & | ^ on integers, any number of times
//	x = max(x, t)           or min, on integers
//	if t > x { x = t }      with any order comparison of integers
//	x = c                   for the same c wherever the loop sets x
//	x = x || t, x = x && t  and what sets x to true, or to false
//
// Any of them can run under conditions that are such a t. The loop can use the
// running value for nothing else, since it varies, see allows.
type laneFold struct {
	*laneLoop
	self  func(ssa.Value) bool // the running value at the start of an iteration
	known map[ssa.Value]bool   // that belong to the form
	op    string
	sets  []laneSetting
	conds []*ssa.If
}

// laneSetting is a value that replaces the running one when control goes from
// one block to another.
type laneSetting struct {
	v        ssa.Value
	from, to *ssa.BasicBlock
}

func (l *laneLoop) foldsPhi(x *ssa.Phi) bool {
	w := &laneFold{laneLoop: l, self: func(v ssa.Value) bool { return v == x }, known: map[ssa.Value]bool{}}
	for i, p := range x.Block().Preds {
		if l.Body[p] && !w.walk(x.Edges[i], p, x.Block()) {
			return false
		}
	}
	return w.valid()
}

// foldsMemory is foldsPhi for a variable in memory. The loop has to know the
// address of everything else that it reads and writes.
func (l *laneLoop) foldsMemory(store *ssa.Store) bool {
	ptr, n := l.value(store.Addr), width(store.Val.Type())
	if ptr.Object == nil && (ptr.Values == nil || slices.ContainsFunc(ptr.Values, func(at int64) bool { return l.names(at, n) != 0 })) || ptr.Object != nil && ptr.Object.Escaped {
		return false
	}
	var loads []ssa.Value
	for at := range l.Body {
		for _, ins := range at.Instrs {
			uses, ok := l.memoryReads(ins)
			if !ok {
				return false
			}
			if x, ok := ins.(*ssa.Store); ok && x != store {
				uses = []ssa.Value{x.Addr}
			}
			load, _ := ins.(*ssa.UnOp)
			for _, x := range uses {
				switch {
				case l.local(x) != nil || l.inLoop(x):
				case !l.sameVariable(x, store.Addr):
					if l.overlaps(x, store.Addr) {
						return false
					}
				case load == nil:
					return false
				default:
					loads = append(loads, load)
				}
			}
		}
	}
	w := &laneFold{laneLoop: l, self: func(v ssa.Value) bool { return slices.Contains(loads, v) }, known: map[ssa.Value]bool{}}
	return w.walk(store.Val, store.Block(), nil) && w.valid()
}

// decide adds the branches that decide whether control goes somewhere.
func (w *laneFold) decide(from, to *ssa.BasicBlock) {
	w.code(w.fn).Deciders(from, to, func(x *ssa.If) {
		if w.Body[x.Block()] && x.Block() != w.Test && !slices.Contains(w.conds, x) {
			w.conds = append(w.conds, x)
		}
	})
}

// walk follows how an iteration computes the next running value v.
func (w *laneFold) walk(v ssa.Value, from, to *ssa.BasicBlock) bool {
	if w.code(w.fn).Dies[from] {
		return true
	}
	w.decide(from, to)
	if w.self(v) || w.known[v] {
		return true
	}
	if !w.varies[v] {
		w.sets = append(w.sets, laneSetting{v, from, to})
		return true
	}
	w.known[v] = true
	combine := func(op string, x, y ssa.Value) bool {
		if !w.varies[x] {
			x, y = y, x
		}
		if w.op == "" {
			w.op = op
		}
		return w.op == op && hasInfo(v.Type(), types.IsInteger) && !w.varies[y] && w.walk(x, from, to)
	}
	switch v := v.(type) {
	case *ssa.Phi:
		if slices.ContainsFunc(w.code(w.fn).Loops, func(l *flow.Loop) bool { return l.Header == v.Block() }) {
			return false
		}
		for i, p := range v.Block().Preds {
			if !w.walk(v.Edges[i], p, v.Block()) {
				return false
			}
		}
		return true
	case *ssa.BinOp:
		if v.Op == token.SUB {
			return w.varies[v.X] && combine("+", v.X, v.Y)
		}
		return commutes(v.Op) && combine(v.Op.String(), v.X, v.Y)
	case *ssa.Call:
		fn, ok := v.Call.Value.(*ssa.Builtin)
		return ok && (fn.Name() == "max" || fn.Name() == "min") && len(v.Call.Args) == 2 && combine(fn.Name(), v.Call.Args[0], v.Call.Args[1])
	}
	return false
}

// valid reports whether what walk found is one of the forms.
func (w *laneFold) valid() bool {
	var flags, orders []*ssa.If // conditions on the running value
	for _, x := range w.conds {
		cond, order := x.Cond.(*ssa.BinOp)
		switch {
		case !w.varies[x.Cond]:
			continue
		case w.self(x.Cond):
			flags = append(flags, x)
		case order && (cond.Op == token.LSS || cond.Op == token.LEQ || cond.Op == token.GTR || cond.Op == token.GEQ) &&
			(w.self(cond.X) && !w.varies[cond.Y] || w.self(cond.Y) && !w.varies[cond.X]):
			orders = append(orders, x)
		default:
			return false
		}
	}
	all := func(ok func(laneSetting) bool) bool {
		return !slices.ContainsFunc(w.sets, func(s laneSetting) bool { return !ok(s) })
	}
	valid := false
	switch {
	case w.op != "" || len(w.sets) == 0:
		valid = len(w.sets) == 0 && len(flags)+len(orders) == 0
	case len(flags)+len(orders) == 0:
		valid = all(func(s laneSetting) bool {
			ins, ok := s.v.(ssa.Instruction)
			return flow.EqualValue(s.v, w.sets[0].v) && (!ok || !w.Body[ins.Block()])
		})
	case len(flags) == 0 && len(orders) == 1 && hasInfo(w.sets[0].v.Type(), types.IsInteger):
		cond := orders[0].Cond.(*ssa.BinOp)
		t := cond.X
		if w.self(t) {
			t = cond.Y
		}
		for way := range 2 {
			valid = valid || all(func(s laneSetting) bool { return s.follows(orders[0], way) && w.reads(t, s.v) })
		}
	case len(orders) == 0:
		for way, to := range []bool{false, true} {
			// Anything but the constant may only replace the opposite.
			valid = valid || all(func(s laneSetting) bool {
				c, ok := s.v.(*ssa.Const)
				return ok && constant.BoolVal(c.Value) == to || slices.ContainsFunc(flags, func(x *ssa.If) bool { return s.follows(x, way) })
			})
		}
	}
	if valid {
		for _, x := range slices.Concat(flags, orders) {
			w.folds[x] = true
		}
	}
	return valid
}

// follows reports whether the setting happens only if a branch goes a certain
// way.
func (s laneSetting) follows(x *ssa.If, way int) bool {
	to := x.Block().Succs[way]
	return to != x.Block().Succs[1-way] && (s.to == to && s.from == x.Block() || len(to.Preds) == 1 && to.Dominates(s.from))
}

// reads reports whether x and y are the same value, or the same word of the lane
// that the loop selects.
func (l *laneLoop) reads(x, y ssa.Value) bool {
	if f, g := l.value(x), l.value(y); flow.EqualValue(x, y) || f.Values != nil && slices.Equal(f.Values, g.Values) {
		return true
	}
	switch x := x.(type) {
	case *ssa.UnOp:
		if y, ok := y.(*ssa.UnOp); !ok || x.Op != token.MUL || y.Op != token.MUL || l.lanes || !l.inLoop(x.X) {
			return false
		}
	case *ssa.IndexAddr:
		if _, ok := y.(*ssa.IndexAddr); !ok {
			return false
		}
	case *ssa.FieldAddr:
		if y, ok := y.(*ssa.FieldAddr); !ok || x.Field != y.Field {
			return false
		}
	default:
		return false
	}
	return slices.EqualFunc(x.(ssa.Instruction).Operands(nil), y.(ssa.Instruction).Operands(nil), func(x, y *ssa.Value) bool { return l.reads(*x, *y) })
}

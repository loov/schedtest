package typed

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) storesAppend(call *ssa.Call, header *cell) bool {
	for _, use := range *call.Referrers() {
		if store, ok := use.(*ssa.Store); ok && c.cells[store.Addr] == header {
			return true
		}
	}
	return false
}

// Each site must execute at most once per actor. For a captured
// header that grows in place, reserve space for both sides of every
// branch. Reslices can move to a new backing in planGrowth.
func (c *compiler) planAppends() error {
	c.appends = map[*ssa.Call][]*ssa.Store{}
	type updates struct {
		count, elements, largest int
		singleStore              bool
	}
	headers := map[*cell]*updates{}
	var order []*cell
	counts := map[*ssa.Function]int{}
	for _, e := range c.entries {
		counts[e.fn]++
	}
	for _, fn := range c.functions {
		for _, b := range fn.Blocks {
			for _, ins := range b.Instrs {
				x, ok := ins.(*ssa.Call)
				if !ok {
					continue
				}
				op, ok := x.Call.Value.(*ssa.Builtin)
				if !ok || op.Object() != types.Universe.Lookup("append") {
					continue
				}
				args := x.Call.Args
				if len(args) != 2 || !singleVisit(b) {
					return at(fn, x.Pos(), "need a bounded append")
				}
				if args[0] == args[1] && c.actors[fn] {
					if _, ok := args[0].(*ssa.Call); ok {
						// No literal stores for append(buf, buf...).
						c.appends[x] = []*ssa.Store{}
						continue
					}
				}
				view, stores := codegen.LiteralArgs(args[1], x)
				if len(stores) == 0 {
					return at(fn, x.Pos(), "need individual append operands")
				}
				c.appends[x] = stores
				codegen.OmitLiteral(view, stores, c.omit)
				if view.X.(*ssa.Alloc).Heap {
					for _, s := range stores {
						c.access(s, "write")
					}
				}
				// Reslices get a bounded alternative backing once the scan
				// has bound their source array.
				switch args[0].(type) {
				case *ssa.Slice, *ssa.Call:
					if c.actors[fn] {
						continue
					}
				}
				load, ok := args[0].(*ssa.UnOp)
				if !ok || load.Op != token.MUL || c.cells[load.X] == nil {
					return at(fn, x.Pos(), "need a captured slice")
				}
				header := c.cells[load.X]
				array := header.target
				if array == nil || !array.array || len(array.backing.columns) > 0 {
					return at(fn, x.Pos(), "need a fixed append backing")
				}
				if c.storesAppend(x, header) {
					if headers[header] == nil {
						headers[header] = &updates{singleStore: true}
						order = append(order, header)
					}
					u := headers[header]
					u.elements += counts[fn] * len(stores)
					u.count += counts[fn]
					u.largest = max(u.largest, len(stores))
					u.singleStore = u.singleStore && singleUser(x) != nil
				}
			}
		}
	}
	for _, h := range order {
		u, a := headers[h], h.target
		n, capacity := len(a.members), cap(a.members)
		if u.singleStore && n+u.elements <= capacity {
			length := &cell{field: fmt.Sprintf("X%d", len(c.shared)), label: h.label + ".len", typ: types.Typ[types.Int], initial: ssa.NewConst(constant.MakeInt64(int64(n)), types.Typ[types.Int])}
			c.shared = append(c.shared, length)
			// Other headers can point at the same backing with a different length.
			view := *a
			view.length = length
			h.target = &view
			continue
		}
		// In any order, each append either retains the capacity,
		// doubles it, or adds at most the largest literal.
		for range u.count {
			capacity = max(2*capacity, capacity+u.largest)
			if capacity > 64 {
				break
			}
		}
		if c.growing == nil {
			c.growing = map[*cell]int{}
		}
		c.growing[h] = capacity
	}
	return nil
}

func singleVisit(b *ssa.BasicBlock) bool {
	seen := map[*ssa.BasicBlock]bool{}
	var returns func(*ssa.BasicBlock) bool
	returns = func(block *ssa.BasicBlock) bool {
		if seen[block] {
			return false
		}
		seen[block] = true
		for _, next := range block.Succs {
			if next == b || returns(next) {
				return true
			}
		}
		return false
	}
	return !returns(b)
}

func lengthOf(x *ssa.Call) bool {
	op, ok := x.Call.Value.(*ssa.Builtin)
	return ok && op.Object() == types.Universe.Lookup("len")
}

// An observer cannot suspend or mutate the header. A dominating
// length check therefore protects a later load from that same slice.
func (c *compiler) guardedIndex(x *ssa.IndexAddr, base *cell, i int) bool {
	if !c.observers[x.Parent()] || base.length == nil || i < 0 || i >= cap(base.members) {
		return false
	}
	for b := x.Block().Idom(); b != nil; b = b.Idom() {
		branch, ok := b.Instrs[len(b.Instrs)-1].(*ssa.If)
		if !ok || len(b.Succs[0].Preds) != 1 || !b.Succs[0].Dominates(x.Block()) {
			continue
		}
		cmp, ok := branch.Cond.(*ssa.BinOp)
		if !ok {
			continue
		}
		call, ok := cmp.X.(*ssa.Call)
		if !ok || !lengthOf(call) || c.cells[call.Call.Args[0]] != base {
			continue
		}
		n := nonnegative(cmp.Y, -1)
		if (cmp.Op == token.EQL || cmp.Op == token.GEQ) && n > i || cmp.Op == token.GTR && n >= i {
			return true
		}
	}
	return false
}

func (c *compiler) emitAppend(x *ssa.Call, stores []*ssa.Store) {
	src := x.Call.Args[0]
	if a := c.views.growth[x]; a != nil {
		c.emitGrowth(x, a, stores)
		return
	}
	base := c.cells[src]
	if dst := c.cells[x]; dst != nil && c.nodes.roots[dst.backing] != nil {
		c.emitLinkAppend(x, base, dst, stores)
		return
	}
	n := c.expr(src)
	for i, store := range stores {
		c.line("w.Shared.%s[%s+%d]=%s", base.field, n, base.offset+i, c.expr(store.Val))
	}
	c.line("%s=%s+%d", c.vars[x], n, len(stores))
	if len(c.gaps) > 0 && c.memory {
		c.line("acted=true")
	}
}

// One execution per actor lets an append reserve its own backing.
// Use the original addresses on reuse and copy the live prefix only
// when the requested length exceeds the actual capacity.
func (c *compiler) planGrowth(x *ssa.Call, src ssa.Value) bool {
	if !c.actors[x.Parent()] {
		return false
	}
	if v := c.cells[src]; v != nil && c.nodes.roots[v.backing] != nil {
		return c.appendLinks(x, v, c.nodes.roots[v.backing])
	}
	var shared *viewHeader
	if load, ok := src.(*ssa.UnOp); ok && c.growing[c.cells[load.X]] != 0 {
		if !c.storesAppend(x, c.cells[load.X]) {
			return false
		}
		shared = c.views.headers[c.cells[load.X]]
	}
	if shared == nil && !c.actorView(x) {
		return false
	}
	if _, ok := c.actorDescriptor(src); !ok {
		return false
	}
	var capacity int
	count := 0
	if shared != nil {
		// Each writer needs a distinct backing that survives its exit.
		for _, entry := range c.entries {
			if entry.fn == x.Parent() {
				count++
			}
		}
		if count == 0 {
			return false
		}
	} else if fixed := c.cells[src]; fixed != nil {
		capacity = cap(fixed.members)
	} else {
		switch from := src.(type) {
		case *ssa.Slice:
			base := c.cells[from.X]
			if base == nil || !base.array {
				return false
			}
			capacity = cap(base.members)
		case *ssa.Call:
			a := c.views.growth[from]
			if a == nil {
				return false
			}
			capacity = len(a.members)
		default:
			return false
		}
	}
	n := max(capacity+len(c.appends[x]), 2*capacity)
	if shared != nil {
		n = shared.capacityLimit
	}
	if n > 64 {
		return false
	}
	elem := src.Type().Underlying().(*types.Slice).Elem()
	a := &cell{typ: types.NewArray(elem, int64(n))}
	if shared == nil {
		a.local = true
		a.field = fmt.Sprintf("local%d", len(c.locals))
		c.locals = append(c.locals, a)
	} else {
		a.field = fmt.Sprintf("X%d", len(c.shared))
		a.label = shared.label
		c.shared = append(c.shared, a)
	}
	a.initArray(int64(n))
	if _, ok := c.arrayDescriptor(a); !ok || !c.bindView(x) {
		return false
	}
	if count > 1 && !c.reserveBackings(shared, a, count) {
		return false
	}
	if c.views.growth == nil {
		c.views.growth = map[*ssa.Call]*cell{}
	}
	c.views.growth[x] = a
	return true
}

func (c *compiler) emitGrowth(x *ssa.Call, a *cell, stores []*ssa.Store) {
	elem := a.typ.(*types.Array).Elem().Underlying().(*types.Basic)
	src, _ := c.actorDescriptor(x.Call.Args[0])
	c.line("{dst:=%s; roots:=%s", src, c.addressTable(elem, false))
	if len(stores) == 0 {
		c.line("n:=dst[1]*2")
	} else {
		c.line("n:=dst[1]+%d", len(stores))
	}
	c.line("if n>dst[2]{")
	if p := c.views.pool; p != nil && p.rows[0] == a {
		c.line("start:=%d+%s*%d;%s++", c.views.starts[a], p.used.reference(), len(a.members), p.used.reference())
		c.line("for i:=0;i<dst[1];i++{*roots[start+i]=*roots[dst[0]+i]};dst[0]=start")
	} else {
		c.line("for i:=0;i<dst[1];i++{%s[i]=*roots[dst[0]+i]}", a.reference())
		c.line("dst[0]=%d", c.views.starts[a])
	}
	c.line("dst[2]=max(n,2*dst[2])}")
	if len(stores) == 0 {
		// The old prefix is available in dst on both paths.
		c.line("for i:=0;i<dst[1];i++{*roots[dst[0]+dst[1]+i]=*roots[dst[0]+i]}")
	}
	for i, store := range stores {
		c.line("*roots[dst[0]+dst[1]+%d]=%s", i, c.expr(store.Val))
	}
	c.line("dst[1]=n;%s=dst}", c.vars[x])
	if len(c.gaps) > 0 && c.memory {
		c.line("acted=true")
	}
}

// actorView limits aliases to subslices and element addresses. Follow
// both even if the original header no longer has a use of its own.
func liveView(v ssa.Value, live liveSet) bool {
	if live[v] {
		return true
	}
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.IndexAddr:
			if live[x] {
				return true
			}
		case *ssa.Call:
			if b, ok := x.Call.Value.(*ssa.Builtin); ok && b.Object() == types.Universe.Lookup("append") && liveView(x, live) {
				return true
			}
		case *ssa.Phi:
			if liveView(x, live) {
				return true
			}
		case *ssa.Slice:
			if liveView(x, live) {
				return true
			}
		}
	}
	return false
}

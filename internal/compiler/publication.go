package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type viewHeader struct {
	bound *cell
	*cell
	initialLen    int
	capacityLimit int
	required      int
	loaded        bool
	writes        int
	publish       *publication
}

// A check borrows the current actor's array for the duration of the
// check. When that actor exits, only the last publication can survive.
// Reserve a single copy for it. Actors that can retain someone else's
// view across a pause need longer-lived storage.
type publication struct {
	owner                    *ssa.Function
	header                   *viewHeader
	array, saved             *cell
	start, final             int
	offset, length, capacity int
}

// Once slicing succeeds, two bounds with the same base index have
// a fixed difference. A failed bound never reaches the assignment.
func (c *compiler) viewCovers(value ssa.Value, n int) bool {
	if v := c.cells[value]; v != nil {
		return len(v.members) >= n
	}
	x, ok := value.(*ssa.Slice)
	if !ok {
		return false
	}
	low, lok := x.Low.(*ssa.BinOp)
	high, hok := x.High.(*ssa.BinOp)
	if !lok || !hok || low.Op != token.ADD || high.Op != token.ADD || low.X != high.X {
		return false
	}
	a, b := nonnegative(low.Y, -1), nonnegative(high.Y, -1)
	return a >= 0 && b >= a && b-a >= n
}

func (c *compiler) viewStore(h *viewHeader, x *ssa.Store) bool {
	if h.bound != nil {
		v := c.cells[x.Val]
		if v == nil || !v.array || v.length != nil || c.nodes.roots[v.backing] == nil {
			return false
		}
		h.bound = v
		c.omit[x] = true
		return true
	}
	if h.capacityLimit != 0 {
		// A replacement from any other source invalidates the growth
		// bound and the minimum length used by observers.
		call, ok := x.Val.(*ssa.Call)
		if !ok || c.views.growth[call] == nil {
			return false
		}
		load, ok := call.Call.Args[0].(*ssa.UnOp)
		return ok && c.views.headers[c.cells[load.X]] == h
	}
	h.writes++
	if pool := c.views.pool; pool != nil && pool.header == h {
		if pool.dynamic != x.Val || h.writes != 1 {
			return false
		}
		if h.required == 0 {
			return true
		}
		// A prior successful access proves the observer's index is in range.
		for _, use := range *pool.dynamic.Referrers() {
			if index, ok := use.(*ssa.IndexAddr); ok && nonnegative(index.Index, -1) >= h.required-1 && c.before(index, x) {
				return true
			}
		}
		return false
	}
	if h.publish != nil {
		return false
	}
	v := c.cells[x.Val]
	if h.required > 0 && !c.viewCovers(x.Val, h.required) {
		return false
	}
	if v == nil || !v.local {
		_, ok := c.viewOperand(x.Val)
		return ok
	}
	a := v.backing
	if !c.actors[x.Parent()] ||
		c.lanes != nil ||
		!v.array ||
		a == nil ||
		!slices.Contains(c.locals, a) ||
		a.indexValue != nil ||
		c.slotTargets[a] != nil ||
		h.writes != 1 {
		return false
	}
	n := len(a.members)
	elem := a.typ.Underlying().(*types.Array).Elem()
	if !scalar(elem) || n == 0 || len(c.entries)*n > 256 {
		return false
	}
	saved := c.sharedArray(a.typ, h.label)
	if saved == nil {
		return false
	}
	if h.loaded {
		return c.promoteArray(h, a, saved, x.Parent())
	}
	k := elem.Underlying().(*types.Basic).Kind()
	p := &publication{
		owner:    x.Parent(),
		header:   h,
		array:    a,
		saved:    saved,
		start:    len(c.refs.roots[k]),
		final:    c.views.starts[saved],
		offset:   v.offset,
		length:   len(v.members),
		capacity: cap(v.members),
	}
	for id := range c.entries {
		for i := range n {
			location := fmt.Sprintf("w.Actors[%d].%s[%d]", id, a.field, i)
			c.refs.roots[k] = append(c.refs.roots[k], &cell{typ: elem, selection: location})
		}
	}
	h.publish = p
	c.views.publications = append(c.views.publications, p)
	return true
}

func (c *compiler) emitViewStore(h *viewHeader, v ssa.Value) {
	if pool := c.views.pool; pool != nil && pool.header == h && pool.local != nil && pool.dynamic == nil {
		view := c.cells[v]
		c.line("%s=[3]int{%s+%d,%d,%d}", h.reference(), c.vars[pool.alloc], view.offset, len(view.members), cap(view.members))
		return
	}
	p := h.publish
	if p == nil {
		src, _ := c.viewOperand(v)
		c.line("%s=%s", h.reference(), src)
		return
	}
	c.line("%s=%s{}", p.saved.reference(), p.saved.typ)
	c.line("%s=[3]int{%d+id*%d,%d,%d}", h.reference(), p.start+p.offset, len(p.array.members), p.length, p.capacity)
}

func (c *compiler) retainPublications(fn *ssa.Function) {
	for _, p := range c.views.publications {
		if fn == nil || p.owner == fn {
			c.line("if %s[0]==%d+id*%d{%s=%s;%s[0]=%d}",
				p.header.reference(), p.start+p.offset, len(p.array.members),
				p.saved.reference(), p.array.reference(),
				p.header.reference(), p.final+p.offset)
		}
	}
}

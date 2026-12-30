package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// A helper may permute its arguments or return one of several addresses.
// Save a cell number in the frame and resolve it against the current
// snapshot on each use. Forwarding a number across calls needs no remap.
type references struct {
	captured map[*ssa.Call]int
	table    *cell
	shared   map[*cell]bool
	slots    map[ssa.Value]bool
	stores   []*ssa.Store
	values   map[ssa.Value]bool
	roots    map[types.BasicKind][]*cell
	fresh    map[*ssa.Alloc][]*cell
}

func (r *references) init() {
	if r.values == nil {
		r.values = map[ssa.Value]bool{}
		r.roots = map[types.BasicKind][]*cell{}
	}
}

func (r *references) number(v *cell) int {
	r.init()
	k := v.typ.Underlying().(*types.Basic).Kind()
	if i := slices.Index(r.roots[k], v); i >= 0 {
		return i
	}
	r.roots[k] = append(r.roots[k], v)
	return len(r.roots[k]) - 1
}

// A captured pointer into a setup array can move between shared
// elements. Use the same cell numbers as slice descriptors. Every
// store must supply a non-nil address that survives the actor.
func (c *compiler) sharedPointer(h *cell) bool {
	v := h.target
	if v == nil || v.backing == nil || v.local || v.indexValue != nil || !scalar(v.typ) {
		return false
	}
	if _, ok := c.fixedView(v.backing); !ok {
		return false
	}
	c.refs.sharedInit()
	h.field = fmt.Sprintf("X%d", len(c.shared))
	c.shared = append(c.shared, &cell{field: h.field, typ: types.Typ[types.Int], label: h.label, input: strconv.Itoa(c.refs.number(v))})
	h.target = nil
	c.refs.shared[h] = true
	for key, cell := range c.cells {
		if cell == h {
			c.refs.slots[key] = true
		}
	}
	return true
}

func (r *references) sharedInit() {
	if r.slots == nil {
		r.slots = map[ssa.Value]bool{}
	}
	if r.shared == nil {
		r.shared = map[*cell]bool{}
	}
}

func (c *compiler) sharedElement(v ssa.Value) bool {
	if cell := c.cells[v]; cell != nil && scalar(cell.typ) && slices.Contains(c.shared, cell) {
		return true
	}
	index, ok := v.(*ssa.IndexAddr)
	if !ok {
		return false
	}
	if p := c.views.pool; p != nil && p.dynamic == index.X {
		return true
	}
	if a := c.cells[index.X]; a != nil && a.array && slices.Contains(c.shared, a.backing) {
		return true
	}
	load, ok := index.X.(*ssa.UnOp)
	return ok && c.views.values[load] && c.views.headers[c.cells[load.X]] != nil
}

func (c *compiler) nullableReference(v ssa.Value) bool {
	if !c.refs.values[v] {
		return false
	}
	switch x := v.(type) {
	case *ssa.Lookup, *ssa.Phi:
		return true
	case *ssa.UnOp:
		return !c.refs.shared[c.cells[x.X]]
	}
	return false
}

// A fixed element and a saved reference can name the same cell.
// Compare their addresses in this snapshot, never a pointer retained
// from before a pause or the ordinal of a possibly aliased root.
func (c *compiler) compareReferences(x *ssa.BinOp) bool {
	if (x.Op != token.EQL && x.Op != token.NEQ) || !c.refs.values[x.X] && !c.refs.values[x.Y] {
		return false
	}
	for _, v := range []ssa.Value{x.X, x.Y} {
		if c.refs.values[v] {
			if c.nullableReference(v) {
				return false
			}
			continue
		}
		if elem, ok := v.(*ssa.IndexAddr); !ok || c.cells[elem] == nil || c.cells[elem].backing == nil || !scalar(c.cells[elem].typ) {
			return false
		}
	}
	return true
}

func nilOperand(x *ssa.BinOp) ssa.Value {
	if k, ok := x.Y.(*ssa.Const); ok && k.IsNil() {
		return x.X
	}
	if k, ok := x.X.(*ssa.Const); ok && k.IsNil() {
		return x.Y
	}
	return nil
}

// Bind changing arguments before scanning a recursive body. A later
// call from another function cannot change an already compiled binding.
func (c *compiler) referenceParam(p *ssa.Parameter, i int, arg ssa.Value) bool {
	ptr, ok := p.Type().Underlying().(*types.Pointer)
	if !ok || !scalar(ptr.Elem()) {
		return false
	}
	if c.refs.values[p] || c.refs.values[arg] {
		return true
	}
	if c.cells[arg].indexValue != nil && !elementUses(p) {
		return true
	}
	if prev := c.cells[p]; prev != nil {
		return prev != c.cells[arg] && prev.indexValue == nil
	}
	for _, b := range p.Parent().Blocks {
		for _, ins := range b.Instrs {
			if call, ok := ins.(*ssa.Call); ok && call.Call.StaticCallee() == p.Parent() && call.Call.Args[i] != p {
				return true
			}
		}
	}
	return false
}

func (c *compiler) bindReference(v ssa.Value) bool {
	if c.refs.values[v] {
		return true
	}
	if _, param := v.(*ssa.Parameter); param {
		if _, started := c.blocks[v.Parent().Blocks[0]]; started {
			return false
		}
	}
	if !addressUses(v, true, c.refs.slots) {
		return false
	}
	c.refs.init()
	c.refs.values[v] = true
	c.variable(v)
	c.cells[v] = &cell{typ: v.Type().Underlying().(*types.Pointer).Elem(), indexValue: v}
	return true
}

func (c *compiler) referenceResult(call *ssa.Call, fn *ssa.Function, i int) bool {
	ptr, ok := fn.Signature.Results().At(i).Type().Underlying().(*types.Pointer)
	if !ok || !scalar(ptr.Elem()) || len(c.targets(call)) != 1 {
		return false
	}
	for _, result := range results(call) {
		if resultIndex(result) != i {
			continue
		}
		if !c.bindReference(result) {
			return false
		}
	}
	return true
}

func (c *compiler) referenceOperand(v ssa.Value) string {
	if c.refs.values[v] {
		return c.vars[v]
	}
	src := c.cells[v]
	if p := c.views.pool; p != nil && p.local != nil && p.local == src.backing {
		return "(" + c.vars[p.alloc] + "+" + src.subscript + ")"
	}
	if src.indexValue != nil {
		return fmt.Sprintf("(%d+%s)", c.views.starts[src.backing], src.subscript)
	}
	return strconv.Itoa(slices.Index(c.refs.roots[src.typ.Underlying().(*types.Basic).Kind()], src))
}

// Collect actuals and returns in source order after all bodies have
// bindings. Only a fixed scalar location that outlives the call can be
// named by a frame. In particular a helper's own locals die on return.
func (c *compiler) resolveReferences() error {
	if len(c.refs.values) == 0 && len(c.refs.stores) == 0 {
		return nil
	}
	for _, store := range c.refs.stores {
		h := c.cells[store.Addr]
		if c.tableSlot(store.Addr) {
			if k, ok := store.Val.(*ssa.Const); ok && k.IsNil() {
				continue
			}
			if load, ok := store.Val.(*ssa.UnOp); ok && c.tableSlot(load.X) {
				continue
			}
		} else if !c.refs.shared[h] {
			continue
		}
		if !c.sharedElement(store.Val) && !c.publishPointer(h, store) {
			return at(store.Parent(), store.Pos(), "need an address into shared storage")
		}
	}
	if err := c.allocateResults(); err != nil {
		return err
	}
	add := func(v ssa.Value) bool {
		if c.refs.values[v] {
			return true
		}
		src := c.cells[v]
		if src == nil || !scalar(src.typ) || src.register != nil || src.selection != "" || src.private && c.memory || c.optional[v] {
			return false
		}
		if p := c.views.pool; p != nil && p.local != nil && src.backing == p.local {
			return p.alloc.Parent() == v.Parent() && (src.indexValue == nil || src.indexValue.Parent() == v.Parent())
		}
		if src.indexValue != nil {
			if src.backing == nil || src.backing.indexValue != nil || src.indexValue.Parent() != v.Parent() {
				return false
			}
			if src.backing.local && c.actors[v.Parent()] && !src.backing.private && slices.Contains(c.locals, src.backing) {
				_, ok := c.arrayDescriptor(src.backing)
				return ok
			}
			_, ok := c.fixedView(src.backing)
			return ok
		}
		base := src
		if src.backing != nil {
			base = src.backing
		}
		if len(base.members) > 64 || !slices.Contains(c.shared, base) && !slices.Contains(c.locals, base) {
			return false
		}
		for _, a := range c.localOwners {
			if owner := c.cells[a]; base == owner || slices.Contains(owner.members, base) {
				return false
			}
		}
		c.refs.number(src)
		return true
	}
	for _, store := range c.refs.stores {
		if k, ok := store.Val.(*ssa.Const); ok && k.IsNil() {
			continue
		}
		if c.nullableReference(store.Val) && !c.tableSlot(store.Addr) || !add(store.Val) {
			return at(store.Parent(), store.Pos(), "need a stable address in a pointer slot")
		}
	}
	for _, fn := range c.functions {
		for _, call := range c.calls[fn] {
			for i, p := range fn.Params {
				if c.refs.values[p] && !add(c.arguments(call)[i]) {
					return at(call.Parent(), call.Pos(), "need a stable scalar address")
				}
			}
			for _, result := range results(call) {
				if !c.refs.values[result] {
					continue
				}
				if _, ok := c.refs.captured[call]; ok {
					continue
				}
				index := resultIndex(result)
				for _, b := range fn.Blocks {
					if c.skipRecovery(b) || len(c.code(b)) == 0 {
						continue
					}
					if ret, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok && !add(ret.Results[index]) {
						return at(fn, ret.Pos(), "need a stable scalar result address")
					}
				}
			}
		}
	}
	for _, v := range c.values {
		if !c.refs.values[v] {
			continue
		}
		dst := c.cells[v]
		t := dst.typ.Underlying().(*types.Basic)
		if len(c.refs.roots[t.Kind()]) == 0 {
			if load, ok := v.(*ssa.UnOp); ok && c.tableSlot(load.X) && c.slotUses(load, false) {
				continue
			}
			return at(v.Parent(), v.Pos(), "need a source for the address")
		}
		index := c.vars[v]
		if c.nullableReference(v) {
			index += "-1"
		}
		dst.selection = "(*(" + c.addressTable(t, c.observers[v.Parent()]) + "[" + index + "]))"
	}
	return nil
}

func (c *compiler) addressTable(t *types.Basic, observer bool) string {
	var expr strings.Builder
	fmt.Fprintf(&expr, "[...]*%s{", t)
	for _, root := range c.refs.roots[t.Kind()] {
		if observer && root.local {
			expr.WriteString("nil,")
			continue
		}
		fmt.Fprintf(&expr, "&%s,", root.reference())
	}
	expr.WriteByte('}')
	return expr.String()
}

// A returned scalar outlives the helper's stack frame. Give each
// single-use call site its own slot. The reference number survives
// arbitrary forwarding, just like an address into a setup array.
func (c *compiler) freshResult(a *ssa.Alloc) bool {
	if !a.Heap || !scalar(a.Type().(*types.Pointer).Elem()) || !singleVisit(a.Block()) {
		return false
	}
	returned := false
	for _, use := range *a.Referrers() {
		switch use.(type) {
		case *ssa.DebugRef, *ssa.Store, *ssa.UnOp:
		case *ssa.Return:
			returned = true
		default:
			return false
		}
	}
	if !returned || !c.bindReference(a) {
		return false
	}
	if c.refs.fresh == nil {
		c.refs.fresh = map[*ssa.Alloc][]*cell{}
	}
	c.refs.fresh[a] = nil
	return true
}

func (c *compiler) allocateResults() error {
	for _, v := range c.values {
		a, ok := v.(*ssa.Alloc)
		if !ok || !c.refs.values[a] {
			continue
		}
		if p := c.views.pool; p != nil && p.alloc == a {
			continue
		}
		for _, call := range c.calls[a.Parent()] {
			if !c.actors[call.Parent()] || !singleVisit(call.Block()) {
				return at(call.Parent(), call.Pos(), "need a single invocation for each returned allocation")
			}
			slot := &cell{typ: c.cells[a].typ, local: true, field: fmt.Sprintf("local%d", len(c.locals))}
			c.locals = append(c.locals, slot)
			c.refs.fresh[a] = append(c.refs.fresh[a], slot)
			c.refs.number(slot)
		}
	}
	return nil
}

func (c *compiler) emitFreshResult(a *ssa.Alloc, slots []*cell) {
	if len(slots) == 1 {
		c.line("%s=%d", c.vars[a], c.refs.number(slots[0]))
		return
	}
	c.line("switch s.callers[depth-1]{")
	for i, call := range c.calls[a.Parent()] {
		c.line("case %d:%s=%d", c.pc[call], c.vars[a], c.refs.number(slots[i]))
	}
	c.line("default:panic(\"invalid allocation caller\")}")
}

// A discarded call still runs. Do not retain its unreachable cells in
// subsequent snapshots, including unselected arms of a tuple return.
func (c *compiler) dropUnusedResults(ret *ssa.Return, call *ssa.Call) {
	for _, v := range c.values {
		a, ok := v.(*ssa.Alloc)
		if !ok || a.Parent() != ret.Parent() || len(c.refs.fresh[a]) == 0 {
			continue
		}
		used := slices.ContainsFunc(results(call), func(r ssa.Value) bool {
			return c.vars[r] != "" && c.vars[r] != "_" && ret.Results[resultIndex(r)] == a
		})
		if !used {
			i := slices.Index(c.calls[a.Parent()], call)
			c.clearLocal(c.refs.fresh[a][i])
		}
	}
}

// A pointer join can select different array elements, or nil. Reserve
// zero for nil exactly as for entries in a pointer array.
func (c *compiler) elementJoin(p *ssa.Phi) bool {
	ptr, ok := p.Type().Underlying().(*types.Pointer)
	if !ok || !scalar(ptr.Elem()) || !c.actors[p.Parent()] || !singleVisit(p.Block()) {
		return false
	}
	for _, use := range *p.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef, *ssa.UnOp:
		case *ssa.BinOp:
			if nilOperand(x) != p {
				return false
			}
		case *ssa.Store:
			if x.Addr != p {
				return false
			}
		default:
			return false
		}
	}
	found := false
	for _, edge := range p.Edges {
		if k, ok := edge.(*ssa.Const); ok && k.IsNil() {
			continue
		}
		x, ok := edge.(*ssa.IndexAddr)
		if !ok || !c.sharedElement(x) {
			return false
		}
		v := c.address(x)
		if v == nil || v.indexValue != nil || v.backing == nil || !scalar(v.typ) {
			return false
		}
		if _, ok := c.fixedView(v.backing); !ok {
			return false
		}
		found = true
	}
	return found && c.bindReference(p)
}

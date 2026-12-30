package typed

import (
	"fmt"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Several actors can allocate at the same site. Only references
// to the allocations survive a pause, so their order of allocation must
// not distinguish two schedules. Number live backings from the shared
// pointer or slice first and then from suspended actors in registration order.
type backingPool struct {
	alloc   *ssa.Alloc
	local   *cell
	header  *viewHeader
	pointer *cell
	rows    []*cell
	used    *cell
	saved   map[ssa.Instruction][]string
}

func (c *compiler) reserveBackings(h *viewHeader, a *cell, count int) bool {
	if c.views.pool != nil || count*len(a.members) > 256 {
		return false
	}
	p := &backingPool{header: h, rows: []*cell{a}, saved: map[ssa.Instruction][]string{}}
	for len(p.rows) < count {
		row := &cell{typ: a.typ, label: a.label, field: fmt.Sprintf("X%d", len(c.shared))}
		row.initArray(int64(len(a.members)))
		c.shared = append(c.shared, row)
		if _, ok := c.arrayDescriptor(row); !ok {
			return false
		}
		p.rows = append(p.rows, row)
	}
	p.used = &cell{typ: types.Typ[types.Int], field: fmt.Sprintf("X%d", len(c.shared)), label: a.label}
	c.shared = append(c.shared, p.used)
	c.views.pool = p
	return true
}

// A suspended helper also keeps the registers saved by its caller.
// Require an unambiguous call site so the PC identifies every root.
func (c *compiler) validateBackings() error {
	p := c.views.pool
	if p == nil {
		return nil
	}
	if len(c.views.headers)+len(c.refs.shared) != 1 || len(c.deferred) != 0 || c.lanes != nil || len(c.timers) != 0 {
		return at(c.functions[0], c.functions[0].Pos(), "need a single published pointer or slice")
	}
	for v := range c.refs.slots {
		if !c.refs.shared[c.cells[v]] {
			return at(v.Parent(), v.Pos(), "need a shared pointer slot")
		}
	}
	for _, fn := range c.functions {
		calls := c.calls[fn]
		if len(calls) > 0 && (len(calls) != 1 || !c.actors[calls[0].Parent()]) {
			return at(fn, fn.Pos(), "need a single actor call to a helper with shared storage")
		}
	}
	return nil
}

func (c *compiler) saveBacking(ins ssa.Instruction, v ssa.Value, field string) {
	p := c.views.pool
	if p == nil {
		return
	}
	var elem types.Type
	switch {
	case v == p.alloc:
		elem = p.rows[0].typ.(*types.Array).Elem()
	case c.views.values[v]:
		elem = v.Type().Underlying().(*types.Slice).Elem()
		field += "[0]"
	case c.refs.values[v] && !c.nullableReference(v):
		elem = v.Type().Underlying().(*types.Pointer).Elem()
	default:
		return
	}
	if types.Identical(elem.Underlying(), p.rows[0].typ.(*types.Array).Elem().Underlying()) {
		p.saved[ins] = append(p.saved[ins], field)
	}
}

func (c *compiler) emitBackingCopy() {
	p := c.views.pool
	if p == nil {
		return
	}
	a, n := p.rows[0], len(p.rows)
	c.line("func(w *%s) compactBackings(){", c.world)
	c.line("const start=%d;const width=%d", c.views.starts[a], len(a.members))
	c.line("var moved [%d]int; var rows [%d]%s; used:=0", n, n, c.storageType(a))
	c.line("move:=func(addr *int){i:=*addr-start;if uint(i)>=%d*width{return};old:=i/width", n)
	c.line("if moved[old]==0{switch old{")
	for i, row := range p.rows {
		c.line("case %d:rows[used]=%s", i, row.reference())
	}
	c.line("};used++;moved[old]=used};*addr=start+(moved[old]-1)*width+i%%width}")
	if p.header != nil {
		c.line("move(&%s[0])", p.header.reference())
	}
	if p.pointer != nil {
		c.line("move(&%s)", p.pointer.reference())
	}
	if len(p.saved) > 0 {
		c.line("for i:=range w.Actors{s:=&w.Actors[i];switch s.pc{")
		for _, g := range c.offers {
			fields := p.saved[g.ins]
			if calls := c.calls[g.ins.Parent()]; len(calls) == 1 {
				fields = append(fields, p.saved[calls[0]]...)
			}
			if len(fields) > 0 {
				c.line("case %d:", g.pc)
				for _, field := range fields {
					c.line("move(&%s)", field)
				}
			}
		}
		c.line("}}")
	}
	for i, row := range p.rows {
		c.line("%s=rows[%d]", row.reference(), i)
	}
	c.line("%s=used}", p.used.reference())
}

// Promote the actor array at allocation time. Its start is an ordinary
// live register, so the existing spill machinery also retains it across
// a pause before publication. Readers can outlive the original writer.
func (c *compiler) promoteArray(h *viewHeader, local, first *cell, owner *ssa.Function) bool {
	if _, ok := c.views.starts[local]; ok || local.private {
		return false
	}
	var alloc *ssa.Alloc
	for v, cell := range c.cells {
		if a, ok := v.(*ssa.Alloc); ok && cell == local && a.Parent() == owner {
			alloc = a
		}
	}
	if alloc == nil || !singleVisit(alloc.Block()) {
		return false
	}
	if !c.reserveForActor(h, first, owner) {
		return false
	}
	p := c.views.pool
	p.local, p.alloc = local, alloc
	delete(c.omit, alloc)
	c.variable(alloc)
	var rows []string
	for _, row := range p.rows {
		rows = append(rows, "&"+row.reference())
	}
	local.selection = fmt.Sprintf("(*([...]*%s{%s}[(%s-%d)/%d]))", c.storageType(first), strings.Join(rows, ","), c.vars[alloc], c.views.starts[first], len(first.members))
	return true
}

func (c *compiler) reserveForActor(h *viewHeader, first *cell, owner *ssa.Function) bool {
	count := 0
	for _, entry := range c.entries {
		if entry.fn == owner {
			count++
		}
	}
	return count > 0 && c.reserveBackings(h, first, count)
}

// Follow a pointer through helpers returning their argument until we
// reach the allocation or element whose lifetime must be extended.
func (c *compiler) publishedOrigin(v ssa.Value) ssa.Value {
	for {
		call, ok := v.(*ssa.Call)
		if !ok {
			return v
		}
		targets := c.targets(call)
		if len(targets) != 1 || targets[0] == nil {
			return nil
		}
		fn := targets[0]
		var result ssa.Value
		for _, b := range fn.Blocks {
			if ret, ok := b.Instrs[len(b.Instrs)-1].(*ssa.Return); ok {
				if len(ret.Results) != 1 || result != nil && result != ret.Results[0] {
					return nil
				}
				result = ret.Results[0]
			}
		}
		param, ok := result.(*ssa.Parameter)
		if !ok {
			return result
		}
		v = c.arguments(call)[slices.Index(fn.Params, param)]
	}
}

func (c *compiler) publishPointer(h *cell, store *ssa.Store) bool {
	if c.views.pool != nil || !c.actors[store.Parent()] {
		return false
	}
	origin := c.publishedOrigin(store.Val)
	var local *cell
	var typ types.Type
	switch x := origin.(type) {
	case *ssa.Alloc:
		calls := c.calls[x.Parent()]
		if _, ok := c.refs.fresh[x]; !ok || len(calls) != 1 || calls[0].Parent() != store.Parent() || !singleVisit(calls[0].Block()) {
			return false
		}
		typ = types.NewArray(c.cells[x].typ, 1)
	case *ssa.IndexAddr:
		if c.cells[x] == nil {
			return false
		}
		local = c.cells[x].backing
		if local == nil || !local.local || local.indexValue != nil || c.slotTargets[local] != nil {
			return false
		}
		typ = local.typ
	default:
		return false
	}
	first := &cell{typ: typ, label: h.label, field: fmt.Sprintf("X%d", len(c.shared))}
	first.initArray(typ.Underlying().(*types.Array).Len())
	c.shared = append(c.shared, first)
	if _, ok := c.fixedView(first); !ok {
		return false
	}
	if local != nil {
		if !c.promoteArray(nil, local, first, store.Parent()) {
			return false
		}
	} else {
		if !c.reserveForActor(nil, first, store.Parent()) {
			return false
		}
		c.views.pool.alloc = origin.(*ssa.Alloc)
	}
	c.views.pool.pointer = h
	return true
}

package typed

import (
	"fmt"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Several actors can allocate at the same append site. Only references
// to the allocations survive a pause, so their order of allocation must
// not distinguish two schedules. Number live backings from the shared
// header first and then from suspended actors in registration order.
type backingPool struct {
	alloc  *ssa.Alloc
	local  *cell
	header *viewHeader
	rows   []*cell
	used   *cell
	saved  map[ssa.Instruction][]string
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

// Roots currently fit in the shared header and the top frame of each
// actor. Refuse extra places that could retain an address.
func (c *compiler) validateBackings() error {
	p := c.views.pool
	if p == nil {
		return nil
	}
	if len(c.views.headers) != 1 || len(c.refs.slots) != 0 || len(c.deferred) != 0 || len(c.calls) != 0 || c.lanes != nil || len(c.timers) != 0 {
		return at(c.functions[0], c.functions[0].Pos(), "need direct actors and a single published slice")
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
		elem = p.local.typ.(*types.Array).Elem()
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
	c.line("move(&%s[0])", p.header.reference())
	if len(p.saved) > 0 {
		c.line("for i:=range w.Actors{s:=&w.Actors[i];switch s.pc{")
		for _, g := range c.offers {
			if fields := p.saved[g.ins]; len(fields) > 0 {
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
	count := 0
	for _, entry := range c.entries {
		if entry.fn == owner {
			count++
		}
	}
	if count == 0 || !c.reserveBackings(h, first, count) {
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

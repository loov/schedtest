package compiler

import (
	"fmt"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// A node reference is a one-based index into the array for its type.
// The bound is the number of acyclic allocations across all actors.
// Data and links live together so copying a node copies all its fields.
type nodeKind struct {
	id, count  int
	typ        types.Type
	fields     []types.Type
	indirect   bool
	data, used *cell
	edges      []*nodeKind
}

type nodePlan struct {
	release map[ssa.Instruction][]*cell
	kinds   []*nodeKind
	roots   map[*cell]*nodeKind
	values  map[ssa.Value]*nodeKind
	links   map[ssa.Value]*nodeKind
	saved   map[ssa.Instruction][]string
}

func (g *nodePlan) lookup(t types.Type) *nodeKind {
	for _, k := range g.kinds {
		if types.Identical(k.typ, t) {
			return k
		}
	}
	return nil
}

func (g *nodePlan) element(t types.Type) *nodeKind {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		return g.lookup(p.Elem())
	}
	return nil
}

// Scalars and pointers reached through another pointer are one-field
// objects. Their indices and the links of a recursive record use the
// same representation.
func (c *compiler) nodeType(t types.Type) *nodeKind {
	g := &c.nodes
	if k := g.lookup(t); k != nil {
		return k
	}
	if len(g.kinds) >= 64 {
		return nil
	}
	k := &nodeKind{id: len(g.kinds), typ: t}
	switch rec := t.Underlying().(type) {
	case *types.Struct:
		if _, ok := types.Unalias(t).(*types.Named); !ok || !c.allowRecord(t) {
			return nil
		}
		for f := range rec.Fields() {
			k.fields = append(k.fields, f.Type())
		}
	default:
		if _, ptr := rec.(*types.Pointer); !ptr && !scalar(t) {
			return nil
		}
		k.indirect = true
		k.fields = []types.Type{t}
	}
	// Enter the type first so a link can point back to its owner.
	k.edges = make([]*nodeKind, len(k.fields))
	g.kinds = append(g.kinds, k)
	linked := false
	for i, f := range k.fields {
		if scalar(f) {
			continue
		}
		ptr, ok := f.Underlying().(*types.Pointer)
		if ok {
			k.edges[i] = c.nodeType(ptr.Elem())
		}
		if k.edges[i] == nil {
			g.kinds = g.kinds[:k.id]
			return nil
		}
		linked = true
	}
	if !linked && !k.indirect {
		g.kinds = g.kinds[:k.id]
		return nil
	}
	if g.values == nil {
		g.values = map[ssa.Value]*nodeKind{}
		g.links = map[ssa.Value]*nodeKind{}
		g.roots = map[*cell]*nodeKind{}
		g.saved = map[ssa.Instruction][]string{}
	}
	return k
}

func (c *compiler) nodeStorage(t types.Type, label string) *cell {
	v := &cell{typ: t, field: fmt.Sprintf("X%d", len(c.shared)), label: label}
	c.shared = append(c.shared, v)
	return v
}

func (c *compiler) nodeRoot(a *ssa.Alloc, t types.Type) bool {
	array, isArray := t.Underlying().(*types.Array)
	if isArray {
		if array.Len() == 0 || array.Len() > 64 {
			return false
		}
		t = array.Elem()
	}
	ptr, ok := t.Underlying().(*types.Pointer)
	if !ok {
		return false
	}
	_, slice := singleUser(a).(*ssa.Slice)
	_, record := ptr.Elem().Underlying().(*types.Struct)
	if !slice || !isArray {
		if scalar(ptr.Elem()) || !isArray && !record {
			return false
		}
		for _, use := range *a.Referrers() {
			switch use.(type) {
			case *ssa.DebugRef, *ssa.MakeClosure:
			default:
				return false
			}
		}
	}
	k := c.nodeType(ptr.Elem())
	if k == nil {
		return false
	}
	var typ types.Type = types.Typ[types.Int]
	if isArray {
		typ = types.NewArray(typ, array.Len())
	}
	v := c.nodeStorage(typ, a.Comment)
	if isArray {
		v.initArray(array.Len())
	}
	c.cells[a] = v
	c.nodes.roots[v] = k
	return true
}

func (c *compiler) nodeSlot(v ssa.Value) *nodeKind {
	g := &c.nodes
	if len(g.kinds) == 0 {
		return nil
	}
	if k := g.links[v]; k != nil {
		return k
	}
	addr := c.cells[v]
	if addr == nil {
		return nil
	}
	if addr.backing != nil {
		addr = addr.backing
	}
	return g.roots[addr]
}

func (c *compiler) nodeValue(v ssa.Value, k *nodeKind) bool {
	if k.indirect && c.observers[v.Parent()] {
		return false
	}
	ptr, ok := v.Type().Underlying().(*types.Pointer)
	if !ok || !types.Identical(ptr.Elem(), k.typ) {
		return false
	}
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef, *ssa.BinOp, *ssa.FieldAddr:
		case *ssa.UnOp:
			if !k.indirect || x.Op != token.MUL {
				return false
			}
		case *ssa.Store:
			if x.Val != v && !k.indirect {
				return false
			}
		default:
			return false
		}
	}
	c.nodes.values[v] = k
	c.variable(v)
	if k.indirect {
		c.cells[v] = &cell{typ: k.typ, indexValue: v, selection: fmt.Sprintf("w.Shared.nodes%d[%s-1].F0", k.id, c.vars[v])}
		c.nodes.links[v] = k.edges[0]
	}
	return true
}

func (c *compiler) nodeAlloc(x *ssa.Alloc) bool {
	if !c.actors[x.Parent()] || !singleVisit(x.Block()) {
		return false
	}
	t := x.Type().(*types.Pointer).Elem()
	k := c.nodes.lookup(t)
	if _, record := t.Underlying().(*types.Struct); record && k == nil {
		k = c.nodeType(t)
	}
	if k == nil {
		return false
	}
	for _, entry := range c.entries {
		if entry.fn == x.Parent() {
			k.count++
		}
	}
	return c.nodeValue(x, k)
}

func (c *compiler) nodeField(x *ssa.FieldAddr, k *nodeKind) bool {
	if !dereferencesOnly(x) {
		return false
	}
	if c.observers[x.Parent()] && !c.guardedNode(x) {
		return false
	}
	elem := x.Type().(*types.Pointer).Elem()
	c.cells[x] = &cell{typ: elem, indexValue: x.X, selection: fmt.Sprintf("w.Shared.nodes%d[%s-1].F%d", k.id, c.vars[x.X], x.Field)}
	c.nodes.links[x] = k.edges[x.Field]
	return true
}

func (g *nodePlan) compare(x *ssa.BinOp) bool {
	if v := nilOperand(x); v != nil {
		return g.values[v] != nil
	}
	return g.values[x.X] != nil && g.values[x.X] == g.values[x.Y]
}

func (c *compiler) finishNodes() error {
	g := &c.nodes
	if len(g.kinds) == 0 {
		return nil
	}
	fn := c.functions[0]
	if len(c.calls) != 0 || len(c.deferred) != 0 || c.lanes != nil || len(c.timers) != 0 {
		return at(fn, fn.Pos(), "need direct actors for linked records")
	}
	if err := c.finishNodeArrays(fn); err != nil {
		return err
	}
	count := 0
	for _, k := range g.kinds {
		count += k.count
		if k.count == 0 || count > 256 {
			return at(fn, fn.Pos(), "need bounded allocations for each linked record type")
		}
		var fields []*types.Var
		for i, f := range k.fields {
			t := f.Underlying()
			if k.edges[i] != nil {
				t = types.Typ[types.Int]
			}
			fields = append(fields, types.NewField(token.NoPos, nil, fmt.Sprintf("F%d", i), t, false))
		}
		k.data = c.nodeStorage(types.NewArray(types.NewStruct(fields, nil), int64(k.count)), types.TypeString(k.typ, func(*types.Package) string { return "" }))
		k.data.field = fmt.Sprintf("nodes%d", k.id)
		k.used = c.nodeStorage(types.Typ[types.Int], k.data.label)
	}
	return nil
}

// Visit roots in storage order, then scan each copied record once.
// Install the new index before scanning links so cycles and diamonds
// preserve identity without recursion or a map in the snapshot.
func (c *compiler) emitNodeCopy() {
	g := &c.nodes
	if len(g.kinds) == 0 {
		return
	}
	c.line("func(w *%s) compactNodes(){", c.world)
	total := 0
	for _, k := range g.kinds {
		total += k.count
		c.line("old%d:=%s; clear(%s[:]); %s=0; var moved%d [%d]int", k.id, k.data.reference(), k.data.reference(), k.used.reference(), k.id, k.count)
	}
	c.line("var queue [%d][2]int; tail:=0;move:=func(kind int,ptr *int){if *ptr==0{return};i:=*ptr-1;switch kind{", total)
	for _, k := range g.kinds {
		c.line("case %d:dst:=&moved%d[i];"+
			"if *dst==0{j:=%s;%s++;%s[j]=old%d[i];*dst=j+1;queue[tail]=[2]int{kind,j};tail++};*ptr=*dst",
			k.id, k.id, k.used.reference(), k.used.reference(), k.data.reference(), k.id)
	}
	c.line("}}")
	for _, root := range c.shared {
		if k := g.roots[root]; k != nil {
			if root.array {
				c.line("for i:=range %s{move(%d,&%s[i])}", root.reference(), k.id, root.reference())
			} else {
				c.line("move(%d,&%s)", k.id, root.reference())
			}
		}
	}
	for _, a := range c.locals {
		if k := g.roots[a]; k != nil && c.views.pool == nil {
			c.line("for i:=range w.Actors[0].%s{move(%d,&w.Actors[0].%s[i])}", a.field, k.id, a.field)
		}
	}
	if len(g.saved) > 0 {
		c.line("for i:=range w.Actors{s:=&w.Actors[i];switch s.pc{")
		for _, gate := range c.offers {
			if moves := g.saved[gate.ins]; len(moves) != 0 {
				c.line("case %d:", gate.pc)
				for _, move := range moves {
					c.line("%s", move)
				}
			}
		}
		c.line("}}")
	}
	c.line("for head:=0;head<tail;head++{item:=queue[head];switch item[0]{")
	for _, k := range g.kinds {
		if k.indirect && k.edges[0] == nil {
			continue
		}
		c.line("case %d:node:=&%s[item[1]]", k.id, k.data.reference())
		for i, edge := range k.edges {
			if edge != nil {
				c.line("move(%d,&node.F%d)", edge.id, i)
			}
		}
	}
	c.line("}}}")
}

func (c *compiler) nodeExpr(v ssa.Value) string {
	if k, ok := v.(*ssa.Const); ok && k.IsNil() {
		return "0"
	}
	return c.vars[v]
}

// Checks cannot suspend or mutate the world. A second load of the
// very same root still has the value tested on the incoming edge.
func (c *compiler) guardedNode(field *ssa.FieldAddr) bool {
	block := field.Block()
	load, ok := field.X.(*ssa.UnOp)
	if !ok || len(block.Preds) != 1 || c.nodes.roots[c.cells[load.X]] == nil {
		return false
	}
	pred := block.Preds[0]
	branch, ok := pred.Instrs[len(pred.Instrs)-1].(*ssa.If)
	if !ok || pred.Succs[0] == pred.Succs[1] {
		return false
	}
	test, ok := branch.Cond.(*ssa.BinOp)
	if !ok || (test.Op != token.EQL && test.Op != token.NEQ) || (test.Op == token.NEQ) != (pred.Succs[0] == block) {
		return false
	}
	checked, ok := nilOperand(test).(*ssa.UnOp)
	return ok && c.cells[checked.X] == c.cells[load.X]
}

// A straight-line actor with no observers of its pointer slice knows
// the exact backing at every load. It can reuse local array storage
// while still exposing the header accesses to the scheduler.
func (c *compiler) ownsPointerSlice(header *cell) bool {
	if len(c.entries) != 1 || len(c.entries[0].fn.Blocks) != 1 {
		return false
	}
	t, ok := header.typ.Underlying().(*types.Slice)
	if !ok || c.nodes.element(t.Elem()) == nil {
		return false
	}
	for _, check := range c.checks {
		for _, v := range check.captures {
			if v == header {
				return false
			}
		}
	}
	writes := 0
	for _, free := range c.entries[0].fn.FreeVars {
		if c.cells[free] != header {
			continue
		}
		if !dereferencesOnly(free) {
			return false
		}
		for _, use := range *free.Referrers() {
			if _, ok := use.(*ssa.Store); ok {
				writes++
			}
		}
	}
	return writes > 1
}

func (c *compiler) nodeTable(base *ssa.FreeVar, n int64) bool {
	if len(c.nodes.kinds) == 0 || n < 1 || n > 64 {
		return false
	}
	t := base.Type().(*types.Pointer).Elem().Underlying().(*types.Array)
	k := c.nodes.element(t.Elem())
	if k == nil {
		return false
	}
	v := c.nodeStorage(types.NewArray(types.Typ[types.Int], n), base.Name())
	v.initArray(n)
	c.cells[base] = v
	c.nodes.roots[v] = k
	return true
}

func (c *compiler) appendLinks(x *ssa.Call, src *cell, k *nodeKind) bool {
	if len(c.entries) != 1 || x.Parent() != c.entries[0].fn || len(x.Parent().Blocks) != 1 {
		return false
	}
	stores := c.appends[x]
	n := len(src.members) + len(stores)
	if len(stores) == 0 || n <= cap(src.members) || n > 64 {
		return false
	}
	for _, store := range stores {
		if c.nodes.values[store.Val] != k {
			return false
		}
	}
	size := int64(max(n, 2*cap(src.members)))
	a := &cell{typ: types.NewArray(types.Typ[types.Int], size), local: true, field: fmt.Sprintf("local%d", len(c.locals))}
	a.initArray(size)
	c.locals = append(c.locals, a)
	c.nodes.roots[a] = k
	c.cells[x] = &cell{typ: x.Type(), local: true, array: true, backing: a, field: a.field, members: a.members[:n]}
	return true
}

func (c *compiler) emitLinkAppend(x *ssa.Call, src, dst *cell, stores []*ssa.Store) {
	c.line("copy(%s[:],%s[%d:%d])", dst.backing.reference(), src.backing.reference(), src.offset, src.offset+len(src.members))
	for i, store := range stores {
		c.line("%s[%d]=%s", dst.backing.reference(), len(src.members)+i, c.vars[store.Val])
	}
	if c.memory && len(c.gaps) > 0 {
		c.line("acted=true")
	}
}

func (c *compiler) finishNodeArrays(fn *ssa.Function) error {
	for _, h := range c.views.headers {
		if h.bound != nil && h.bound.local {
			return at(fn, fn.Pos(), "need a shared final slice after local replacements")
		}
	}
	for _, local := range c.locals {
		kind := c.nodes.roots[local]
		if kind == nil {
			continue
		}
		if p := c.views.pool; p != nil && p.local == local {
			for _, row := range p.rows {
				c.nodes.roots[row] = kind
			}
			continue
		}
		if c.views.pool != nil || len(c.entries) != 1 || len(fn.Blocks) != 1 {
			return at(fn, fn.Pos(), "need a shared backing for linked elements")
		}
		if last := c.lastArrayUse(fn, local); last != nil {
			if c.nodes.release == nil {
				c.nodes.release = map[ssa.Instruction][]*cell{}
			}
			c.nodes.release[last] = append(c.nodes.release[last], local)
		}
	}
	return nil
}

// The outgoing header still holds the old array until the replacement
// store executes. A saved slice or element may outlive that store.
func (c *compiler) lastArrayUse(fn *ssa.Function, a *cell) ssa.Instruction {
	var last ssa.Instruction
	holds := map[*viewHeader]bool{}
	for _, ins := range c.code(fn.Blocks[0]) {
		if _, debug := ins.(*ssa.DebugRef); debug {
			continue
		}
		for _, arg := range ins.Operands(nil) {
			if arg == nil {
				continue
			}
			if v := c.cells[*arg]; v != nil && v.backing == a {
				last = ins
			}
		}
		if x, ok := ins.(*ssa.Store); ok {
			if h := c.views.headers[c.cells[x.Addr]]; h != nil && h.bound != nil {
				if holds[h] {
					last = ins
				}
				holds[h] = c.cells[x.Val].backing == a
			}
		}
	}
	return last
}

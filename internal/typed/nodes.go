package typed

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
	typ        *types.Named
	data, used *cell
	edges      []*nodeKind
}

type nodePlan struct {
	kinds  []*nodeKind
	roots  map[*cell]*nodeKind
	values map[ssa.Value]*nodeKind
	links  map[ssa.Value]*nodeKind
	saved  map[ssa.Instruction][]string
}

func (c *compiler) nodeType(t types.Type) *nodeKind {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return nil
	}
	rec, ok := n.Underlying().(*types.Struct)
	if !ok || !c.allowRecord(n) {
		return nil
	}
	g := &c.nodes
	for _, k := range g.kinds {
		if types.Identical(k.typ, n) {
			return k
		}
	}
	// Enter the type first so a link can point back to its owner.
	k := &nodeKind{id: len(g.kinds), typ: n, edges: make([]*nodeKind, rec.NumFields())}
	g.kinds = append(g.kinds, k)
	linked := false
	for i := range rec.NumFields() {
		f := rec.Field(i)
		if scalar(f.Type()) {
			continue
		}
		ptr, ok := f.Type().Underlying().(*types.Pointer)
		if !ok || len(g.kinds) > 64 {
			g.kinds = g.kinds[:k.id]
			return nil
		}
		k.edges[i] = c.nodeType(ptr.Elem())
		if k.edges[i] == nil {
			g.kinds = g.kinds[:k.id]
			return nil
		}
		linked = true
	}
	if !linked {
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
	for _, use := range *a.Referrers() {
		switch use.(type) {
		case *ssa.DebugRef, *ssa.MakeClosure:
		default:
			return false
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
	ptr, ok := v.Type().Underlying().(*types.Pointer)
	if !ok || !types.Identical(ptr.Elem(), k.typ) {
		return false
	}
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef, *ssa.BinOp, *ssa.FieldAddr:
		case *ssa.Store:
			if x.Val != v {
				return false
			}
		default:
			return false
		}
	}
	c.nodes.values[v] = k
	c.variable(v)
	return true
}

func (c *compiler) nodeAlloc(x *ssa.Alloc) bool {
	if !c.actors[x.Parent()] || !singleVisit(x.Block()) {
		return false
	}
	k := c.nodeType(x.Type().(*types.Pointer).Elem())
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
	if len(c.calls) != 0 || len(c.deferred) != 0 || c.lanes != nil || len(c.timers) != 0 || c.views.pool != nil {
		return at(fn, fn.Pos(), "need direct actors for linked records")
	}
	count := 0
	for _, k := range g.kinds {
		count += k.count
		if k.count == 0 || count > 256 {
			return at(fn, fn.Pos(), "need bounded allocations for each linked record type")
		}
		var fields []*types.Var
		rec := k.typ.Underlying().(*types.Struct)
		for i := range rec.NumFields() {
			f := rec.Field(i)
			t := f.Type().Underlying()
			if k.edges[i] != nil {
				t = types.Typ[types.Int]
			}
			fields = append(fields, types.NewField(token.NoPos, nil, fmt.Sprintf("F%d", i), t, false))
		}
		k.data = c.nodeStorage(types.NewArray(types.NewStruct(fields, nil), int64(k.count)), k.typ.Obj().Name())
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
		c.line("case %d:dst:=&moved%d[i];if *dst==0{j:=%s;%s++;%s[j]=old%d[i];*dst=j+1;queue[tail]=[2]int{kind,j};tail++};*ptr=*dst", k.id, k.id, k.used.reference(), k.used.reference(), k.data.reference(), k.id)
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

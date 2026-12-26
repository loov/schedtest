package contract

import (
	"go/ast"
	"go/types"
	"slices"
)

// A copied struct gets its own fields, but a write through a slice,
// map or pointer field can still reach storage of the original.
func (c *Rewriter) storagePaths(source ast.Expr, skip, indexes int, visit func([]*types.Var)) {
	c.guardedPaths(c.info, source, skip, nil, visit)
	t := c.info.TypeOf(source)
	if t == nil || skip != 0 || !sharesElement(t, indexes, false) {
		return
	}
	active := map[ast.Expr]bool{}
	var copies func(ast.Expr, []*types.Var)
	copies = func(x ast.Expr, suffix []*types.Var) {
		sel, ok := ast.Unparen(x).(*ast.SelectorExpr)
		if !ok || active[sel] {
			return
		}
		s := c.info.Selections[sel]
		if s == nil || s.Kind() != types.FieldVal {
			return
		}
		t := s.Recv()
		if ptr, ok := t.Underlying().(*types.Pointer); ok {
			t = ptr.Elem()
		}
		var fields []*types.Var
		for _, i := range s.Index() {
			st, ok := t.Underlying().(*types.Struct)
			if !ok {
				return
			}
			field := st.Field(i)
			fields = append(fields, field.Origin())
			t = field.Type()
		}
		path := append(fields, suffix...)
		active[sel] = true
		c.traceValues(single(sel.X), false, map[binding]bool{}, func(base ast.Expr, _ int) {
			if t := c.info.TypeOf(base); t != nil {
				if _, ptr := t.Underlying().(*types.Pointer); ptr {
					return
				}
			}
			c.guardedPaths(c.info, base, 0, nil, func(p []*types.Var) { visit(slices.Concat(p, path)) })
			copies(base, path)
		}, nil, true)
		delete(active, sel)
	}
	copies(source, nil)
}

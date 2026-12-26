package schedtest

import (
	"go/ast"
	"go/token"
	"go/types"
)

// A conversion to a type parameter is not a constant expression.
// In float64(T(16777217)), go/ssa can nevertheless give both conversions
// the same constant value. When T is float32 this loses the rounding.
// Split off the inner conversion into a local. SSA lifts the local after
// emitting the outer conversion, so each uses its own type.
func prepareConversions(info *types.Info, files []*ast.File) {
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			sig := info.Defs[fn.Name].Type().(*types.Signature)
			if sig.TypeParams().Len() != 0 || sig.RecvTypeParams().Len() != 0 {
				prepareConversionBody(info, fn.Body)
			}
		}
	}
}

func prepareConversionBody(info *types.Info, body *ast.BlockStmt) {
	var locals []ast.Stmt
	ast.Inspect(body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			prepareConversionBody(info, lit.Body)
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		at := 0
		if !info.Types[call.Fun].IsType() {
			// SSA turns make with a constant capacity into an array
			// allocation. A type parameter can supply a larger value
			// than that array length (or int64) can represent.
			id, ok := ast.Unparen(call.Fun).(*ast.Ident)
			if !ok || info.Uses[id] != types.Universe.Lookup("make") || len(call.Args) < 2 {
				return true
			}
			at = len(call.Args) - 1
		}
		arg := ast.Unparen(call.Args[at])
		// SSA also drops unary plus.
		for {
			u, ok := arg.(*ast.UnaryExpr)
			if !ok || u.Op != token.ADD {
				break
			}
			arg = ast.Unparen(u.X)
		}
		inner, ok := arg.(*ast.CallExpr)
		if !ok || !info.Types[inner.Fun].IsType() {
			return true
		}
		t, ok := types.Unalias(info.TypeOf(inner)).(*types.TypeParam)
		if !ok {
			return true
		}
		// Only numeric constants can be moved to the start of the
		// function here. T("abc") could allocate a fresh slice.
		c := info.Types[inner.Args[0]]
		if c.Value == nil || !hasInfo(c.Type, types.IsNumeric) {
			return true
		}
		def, use := ast.NewIdent("converted"), ast.NewIdent("converted")
		v := types.NewVar(token.NoPos, nil, def.Name, t)
		info.Defs[def], info.Uses[use] = v, v
		info.Types[use] = info.Types[inner]
		locals = append(locals, &ast.AssignStmt{Lhs: []ast.Expr{def}, Tok: token.DEFINE, Rhs: []ast.Expr{inner}})
		call.Args[at] = use
		return true
	})
	if len(locals) > 0 {
		body.List = append(locals, body.List...)
	}
}

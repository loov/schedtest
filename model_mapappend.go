package schedtest

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

// prepareMapAppends marks the lookup in m[k] = append(m[k], ...) with
// the append position. Go uses mapassign for both accesses, even under
// instrumentation. Match before SSA erases the difference between names
// such as m and an alias initialized from m.
func prepareMapAppends(info *types.Info, files []*ast.File) {
	for _, file := range files {
		for node := range ast.Preorder(file) {
			as, ok := node.(*ast.AssignStmt)
			if !ok || as.Tok != token.ASSIGN || len(as.Lhs) != 1 {
				continue
			}
			left, ok := ast.Unparen(as.Lhs[0]).(*ast.IndexExpr)
			if !ok || !types.IsInterface(info.TypeOf(left.Index)) {
				continue
			}
			call, ok := ast.Unparen(as.Rhs[0]).(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				continue
			}
			fn, ok := ast.Unparen(call.Fun).(*ast.Ident)
			if !ok || info.Uses[fn] != types.Universe.Lookup("append") {
				continue
			}
			read, ok := ast.Unparen(call.Args[0]).(*ast.IndexExpr)
			if ok && sameMapExpr(info, left, read) {
				read.Lbrack = call.Lparen
			}
		}
	}
}

// mapOperand strips representation-preserving conversions before
// comparing operands, as SameSafeExpr does for OCONVNOP.
func mapOperand(info *types.Info, x ast.Expr) ast.Expr {
	for {
		x = ast.Unparen(x)
		call, ok := x.(*ast.CallExpr)
		if !ok || !info.Types[call.Fun].IsType() {
			return x
		}
		from, to := info.TypeOf(call.Args[0]), info.TypeOf(call)
		if !types.IdenticalIgnoreTags(from.Underlying(), to.Underlying()) {
			return x
		}
		x = call.Args[0]
	}
}

// sameMapExpr follows the reusable expressions in cmd/compile's
// ir.SameSafeExpr. In particular a call can produce a different key or
// map on each evaluation.
func sameMapExpr(info *types.Info, x, y ast.Expr) bool {
	x, y = mapOperand(info, x), mapOperand(info, y)
	if !types.Identical(info.TypeOf(x), info.TypeOf(y)) {
		return false
	}
	if a, b := info.Types[x].Value, info.Types[y].Value; a != nil && b != nil {
		return constant.Compare(a, token.EQL, b)
	}
	switch x := x.(type) {
	case *ast.CallExpr:
		b, ok := y.(*ast.CallExpr)
		return ok && info.Types[x.Fun].IsType() && info.Types[b.Fun].IsType() &&
			hasInfo(info.TypeOf(x), types.IsNumeric|types.IsBoolean) && sameMapExpr(info, x.Args[0], b.Args[0])
	case *ast.Ident:
		b, ok := y.(*ast.Ident)
		return ok && info.Uses[x] != nil && info.Uses[x] == info.Uses[b]
	case *ast.SelectorExpr:
		b, ok := y.(*ast.SelectorExpr)
		return ok && info.Uses[x.Sel] == info.Uses[b.Sel] && sameMapExpr(info, x.X, b.X)
	case *ast.StarExpr:
		b, ok := y.(*ast.StarExpr)
		return ok && sameMapExpr(info, x.X, b.X)
	case *ast.IndexExpr:
		b, ok := y.(*ast.IndexExpr)
		return ok && sameMapExpr(info, x.X, b.X) && sameMapExpr(info, x.Index, b.Index)
	case *ast.UnaryExpr:
		switch x.Op {
		case token.ADD, token.SUB, token.NOT, token.XOR:
			b, ok := y.(*ast.UnaryExpr)
			return ok && x.Op == b.Op && sameMapExpr(info, x.X, b.X)
		}
	case *ast.BinaryExpr:
		b, ok := y.(*ast.BinaryExpr)
		return ok && x.Op == b.Op && x.Op >= token.ADD && x.Op <= token.AND_NOT &&
			sameMapExpr(info, x.X, b.X) && sameMapExpr(info, x.Y, b.Y)
	}
	return false
}

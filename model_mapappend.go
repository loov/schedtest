package schedtest

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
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
			if !ok || !info.Types[left].HasOk() { // also recognizes M ~map[K]V
				continue
			}
			// Even for M ~map[any]V, an implicit interface conversion
			// makes the indexes distinct in the compiler. The lookup
			// must check the key before append evaluates its arguments.
			if gosource.SomeTerm(info.TypeOf(left.X), func(t types.Type) bool {
				m, ok := t.(*types.Map)
				return ok && types.IsInterface(m.Key()) && !types.Identical(m.Key(), info.TypeOf(left.Index))
			}) {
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
			// A conversion on the result, even an implicit change of
			// slice type for assignment, prevents the fused mapassign.
			// Strip only conversions whose final type matches the lookup.
			// Do it before SSA construction so the order and key checks
			// both see the lookup as the direct argument to append.
			read, ok := mapOperand(info, call.Args[0]).(*ast.IndexExpr)
			if ok && types.Identical(info.TypeOf(call), info.TypeOf(read)) && sameMapExpr(info, left, read) {
				call.Args[0] = read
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

// mapAppends replaces instructions in the model's private copy of
// the function, before liveness accounts for calls that can park.
type mapAppends map[ssa.Instruction][]ssa.Instruction

func (m mapAppends) emit(dst []ssa.Instruction, ins ssa.Instruction) []ssa.Instruction {
	if replacement, ok := m[ins]; ok {
		return append(dst, replacement...)
	}
	return append(dst, ins)
}

// mapAppendRead identifies the lookup marked by prepareMapAppends.
func mapAppendRead(call *ssa.Call) *ssa.Lookup {
	if len(call.Call.Args) != 2 || !call.Pos().IsValid() {
		return nil
	}
	read, ok := call.Call.Args[0].(*ssa.Lookup)
	if !ok || read.Pos() != call.Pos() {
		return nil
	}
	if b, ok := call.Call.Value.(*ssa.Builtin); !ok || b.Name() != "append" {
		return nil
	}
	return read
}

// orderMapAppends delays the fused lookup until all append arguments
// have run. One can change or even delete the original entry.
func orderMapAppends(fn *ssa.Function) mapAppends {
	var order mapAppends
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			call, ok := ins.(*ssa.Call)
			if !ok {
				continue
			}
			read := mapAppendRead(call)
			if read == nil {
				continue
			}
			if order == nil {
				order = mapAppends{}
			}
			order[read] = nil
			order[call] = []ssa.Instruction{read, call}
			if load := mapVariable(read.X, read); load != nil {
				order.delayVariable(load, read, call)
			}
		}
	}
	return order
}

// A map variable can itself be reassigned by an argument. Go keeps
// the name until mapassign and reads it once for both accesses.
func (m mapAppends) delayVariable(load *ssa.UnOp, read *ssa.Lookup, call *ssa.Call) {
	for _, ref := range *call.Referrers() {
		store, ok := ref.(*ssa.MapUpdate)
		if !ok || store.Value != call {
			continue
		}
		dst := mapVariable(store.Map, store)
		if dst == nil || dst.X != load.X {
			continue
		}
		m[load], m[dst] = nil, nil
		m[call] = []ssa.Instruction{load, read, call}
		update := *store
		update.Map = load
		m[store] = []ssa.Instruction{&update}
	}
}

// mapVariable recognizes a load of a captured map variable used only
// by this access. A selector or explicit dereference evaluates earlier.
func mapVariable(x ssa.Value, access ssa.Instruction) *ssa.UnOp {
	load, ok := x.(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return nil
	}
	var variable bool
	for _, ref := range *load.Referrers() {
		if debug, ok := ref.(*ssa.DebugRef); ok {
			if _, ok := debug.Expr.(*ast.Ident); ok && debug.Pos() == load.Pos() {
				variable = true
			}
		} else if ref != access {
			return nil
		}
	}
	if !variable {
		return nil
	}
	return load
}

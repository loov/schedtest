package typed

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// go/ssa leaves some result cells in memory when a function has
// defers. A cell used only by direct loads and stores is a mutable
// local. Its address can never cross an invocation boundary.
func privateScalar(a *ssa.Alloc) bool {
	if a.Heap || !scalar(a.Type().(*types.Pointer).Elem()) {
		return false
	}
	for _, ins := range *a.Referrers() {
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != a {
				return false
			}
		case *ssa.Store:
			if x.Addr != a {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func localType(v ssa.Value) types.Type {
	if _, ok := v.Type().Underlying().(*types.Slice); ok {
		return types.Typ[types.Int]
	}
	if _, ok := v.(*ssa.IndexAddr); ok {
		return types.Typ[types.Int]
	}
	if a, ok := v.(*ssa.Alloc); ok {
		return a.Type().(*types.Pointer).Elem().Underlying()
	}
	return v.Type().Underlying()
}

func zeroValue(t types.Type) string {
	if types.Identical(t.Underlying(), types.Typ[types.Bool]) {
		return "false"
	}
	return "0"
}

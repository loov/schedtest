package compiler

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// A method expression takes the condition as its only argument. Check
// the thunk calls the original declaration directly before using its
// method identity for a captured callback.
func CondThunk(fn *ssa.Function) bool {
	if fn.Synthetic == "" || len(fn.Params) != 1 || len(fn.FreeVars) != 0 ||
		len(fn.Blocks) != 1 || len(fn.Blocks[0].Instrs) != 2 {
		return false
	}
	recv := fn.Params[0]
	ptr, ok := types.Unalias(recv.Type()).(*types.Pointer)
	if !ok || !syncType(ptr.Elem(), "Cond") {
		return false
	}
	ins := fn.Blocks[0].Instrs
	call, calls := ins[0].(*ssa.Call)
	ret, returns := ins[1].(*ssa.Return)
	return calls && returns && len(ret.Results) == 0 && len(call.Call.Args) == 1 &&
		(method(call, recv, "Signal") || method(call, recv, "Broadcast") || method(call, recv, "Wait")) &&
		fn.Object() == call.Call.StaticCallee().Object()
}

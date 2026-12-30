package compiler

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// StoresRecovery recognizes a deferred closure whose only effect is
// to store the result of recover into its captured interface.
func StoresRecovery(c *ssa.MakeClosure) bool {
	fn := c.Fn.(*ssa.Function)
	if len(fn.Blocks) != 1 || len(c.Bindings) != 1 || fn.Signature.Results().Len() != 0 {
		return false
	}
	code := recoveryBody(fn.Blocks[0])
	if len(code) != 3 {
		return false
	}
	call, ok := code[0].(*ssa.Call)
	if !ok || !callsRecover(call) {
		return false
	}
	store, ok := code[1].(*ssa.Store)
	_, ret := code[2].(*ssa.Return)
	return ok && ret && store.Addr == fn.FreeVars[0] && store.Val == call
}

// The supported scalar payloads have no methods. All supported runtime
// faults implement both error and runtime.Error, including panic(nil).
// RuntimeAssertion reports whether a recovery tests for error or runtime.Error.
func RuntimeAssertion(x *ssa.TypeAssert) bool {
	if types.Identical(x.AssertedType, types.Universe.Lookup("error").Type()) {
		return true
	}
	if pkg := x.Parent().Prog.ImportedPackage("runtime"); pkg != nil {
		obj := pkg.Pkg.Scope().Lookup("Error")
		return obj != nil && types.Identical(x.AssertedType, obj.Type())
	}
	return false
}

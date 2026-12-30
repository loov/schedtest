package compiler

import (
	"golang.org/x/tools/go/ssa"
)

// UnusedReceiver returns the one method that takes a without ever
// reading or capturing the receiver. Other uses require real storage.
func UnusedReceiver(a *ssa.Alloc, target func(*ssa.Call) *ssa.Function) *ssa.Function {
	if !a.Heap {
		return nil
	}
	call, ok := onlyUser(a).(*ssa.Call)
	if !ok || len(call.Call.Args) == 0 || call.Call.Args[0] != a {
		return nil
	}
	fn := target(call)
	if fn == nil || fn.Signature.Recv() == nil || len(fn.Blocks) == 0 {
		return nil
	}
	for _, use := range *fn.Params[0].Referrers() {
		if _, debug := use.(*ssa.DebugRef); !debug {
			return nil
		}
	}
	return fn
}

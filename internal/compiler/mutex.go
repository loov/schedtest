package compiler

import (
	"go/types"
)

// Recognize the standard declaration, including type aliases. A
// similarly shaped type can have arbitrary methods.
func isMutex(t types.Type) bool     { return syncType(t, "Mutex") }
func isRWMutex(t types.Type) bool   { return syncType(t, "RWMutex") }
func isWaitGroup(t types.Type) bool { return syncType(t, "WaitGroup") }

func syncType(t types.Type, name string) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	pkg := obj.Pkg()
	return pkg != nil && pkg.Path() == "sync" && pkg.Scope().Lookup(name) == obj
}

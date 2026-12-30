package typed

import (
	"go/types"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type mutexOps struct {
	typ          types.Type
	lock, unlock types.Object
}

func mutexMethods(prog *ssa.Program) mutexOps {
	pkg := prog.ImportedPackage("sync")
	if pkg == nil {
		return mutexOps{}
	}
	t := pkg.Pkg.Scope().Lookup("Mutex").Type()
	method := func(name string) types.Object {
		obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(t), false, pkg.Pkg, name)
		return obj
	}
	return mutexOps{t, method("Lock"), method("Unlock")}
}

func (c *compiler) mutexCall(x *ssa.Call) bool {
	if c.mutex.typ == nil || len(x.Call.Args) != 1 {
		return false
	}
	v := c.cells[x.Call.Args[0]]
	if v == nil || !types.Identical(v.typ, c.mutex.typ) {
		return false
	}
	switch x.Call.StaticCallee().Object() {
	case c.mutex.lock:
		c.pause(x, "lock", 1)
		c.blocked[c.pc[x]] = v
	case c.mutex.unlock:
		// Without a try operation, the release and preceding action
		// form one step. TryLock remains outside this subset.
	default:
		return false
	}
	return true
}

func (c *compiler) emitMutex(x *ssa.Call) {
	field := c.cells[x.Call.Args[0]].field
	if x.Call.StaticCallee().Object() == c.mutex.lock {
		c.line("w.Shared.%s=true", field)
		return
	}
	c.line("if !w.Shared.%s{", field)
	c.fail(fault{text: fixed.AssertionPrefix(x.Parent(), x.Pos()) + "sync: unlock of unlocked mutex"})
	c.line("};w.Shared.%s=false", field)
	if len(c.gaps) > 0 {
		c.line("acted=true")
	}
}

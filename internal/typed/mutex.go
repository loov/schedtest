package typed

import (
	"go/types"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type mutexOps struct {
	typ               types.Type
	lock, unlock, try types.Object
	observable        bool
	releases          []ssa.CallInstruction
}

func mutexMethods(prog *ssa.Program) mutexOps {
	pkg := prog.ImportedPackage("sync")
	if pkg == nil {
		return mutexOps{}
	}
	t := pkg.Pkg.Scope().Lookup("Mutex").Type()
	return mutexOps{typ: t, lock: syncMethod(t, "Lock"), unlock: syncMethod(t, "Unlock"), try: syncMethod(t, "TryLock")}
}

func (c *compiler) mutexCall(x *ssa.Call) bool {
	if c.mutex.typ == nil || len(x.Call.Args) != 1 {
		return false
	}
	v := c.cells[x.Call.Args[0]]
	if v == nil || !types.Identical(v.typ, c.mutex.typ) {
		return false
	}
	switch c.callee(x).Object() {
	case c.mutex.lock:
		c.pause(x, "lock", 1)
		c.blocked[c.pc[x]] = v
	case c.mutex.unlock:
		c.mutex.releases = append(c.mutex.releases, x)
	case c.mutex.try:
		c.mutex.observable = true
		c.variable(x)
		c.pause(x, "try lock", 1)
	default:
		return false
	}
	return true
}

// A try in any worker makes a release observable, including releases
// scanned before the try. Delay assigning those gates until all helpers
// have been visited.
func (c *compiler) planUnlocks() {
	if !c.mutex.observable {
		return
	}
	for _, x := range c.mutex.releases {
		if d, ok := x.(*ssa.Defer); ok {
			c.deferOffer(d, "Mutex.Unlock")
		} else {
			c.pause(x, "Mutex.Unlock", 1)
		}
		c.gaps[x] = true
	}
}

func (c *compiler) emitMutex(x *ssa.Call) {
	field := c.cells[x.Call.Args[0]].field
	if len(c.gaps) > 0 && c.mutex.observable {
		c.line("acted=true")
	}
	switch c.callee(x).Object() {
	case c.mutex.try:
		c.line("%s=!w.Shared.%s;w.Shared.%s=true", c.vars[x], field, field)
		return
	case c.mutex.lock:
		c.line("w.Shared.%s=true", field)
		return
	}
	c.line("if !w.Shared.%s{", field)
	c.fail(fault{text: fixed.AssertionPrefix(x.Parent(), x.Pos()) + "sync: unlock of unlocked mutex"})
	c.line("};w.Shared.%s=false", field)
	if len(c.gaps) > 0 && !c.mutex.observable {
		c.line("acted=true")
	}
}

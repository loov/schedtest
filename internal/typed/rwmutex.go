package typed

import (
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type rwMethods struct {
	typ                                   types.Type
	read, write, runlock, unlock, tryRead types.Object
	drain                                 map[ssa.Instruction]int
}

func rwMutexMethods(prog *ssa.Program) rwMethods {
	pkg := prog.ImportedPackage("sync")
	if pkg == nil {
		return rwMethods{}
	}
	t := pkg.Pkg.Scope().Lookup("RWMutex").Type()
	return rwMethods{
		typ:  t,
		read: syncMethod(t, "RLock"), write: syncMethod(t, "Lock"),
		runlock: syncMethod(t, "RUnlock"), unlock: syncMethod(t, "Unlock"),
		tryRead: syncMethod(t, "TryRLock"),
		drain:   map[ssa.Instruction]int{},
	}
}

func (c *compiler) isRW(t types.Type) bool {
	return c.rw.typ != nil && types.Identical(t, c.rw.typ)
}

// Count is the reader count, or -1 while a writer holds the lock.
// An announced writer excludes new readers until the count drains.
func rwStorage() types.Type {
	field := func(name string) *types.Var { return types.NewField(0, nil, name, types.Typ[types.Int], false) }
	return types.NewStruct([]*types.Var{field("Count"), field("Writer")}, nil)
}

func (c *compiler) initialLock(x *ssa.Call) bool {
	if len(x.Call.Args) != 1 || x.Call.StaticCallee() == nil {
		return false
	}
	v := c.cells[x.Call.Args[0]]
	if v == nil || c.mutex.typ == nil {
		return false
	}
	op := x.Call.StaticCallee().Object()
	if types.Identical(v.typ, c.mutex.typ) {
		held := v.initial != nil && constant.BoolVal(v.initial.Value)
		if op == c.mutex.lock && !held || op == c.mutex.unlock && held {
			v.initial = ssa.NewConst(constant.MakeBool(!held), types.Typ[types.Bool])
			return true
		}
		return false
	}
	if !c.isRW(v.typ) {
		return false
	}
	var n int64
	if v.initial != nil {
		n, _ = constant.Int64Val(v.initial.Value)
	}
	switch {
	case op == c.rw.read && n >= 0:
		n++
	case op == c.rw.runlock && n > 0:
		n--
	case op == c.rw.write && n == 0:
		n = -1
	case op == c.rw.unlock && n == -1:
		n = 0
	default:
		return false
	}
	v.initial = ssa.NewConst(constant.MakeInt64(n), types.Typ[types.Int])
	return true
}

func (c *compiler) rwBlocked(g offer, field string) string {
	if c.rw.drain[g.ins] == g.pc {
		return field + ".Count!=0"
	}
	if c.mutex.uses[g.ins].op == c.rw.read {
		return field + ".Count<0||" + field + ".Writer>0"
	}
	return field + ".Count<0||" + field + ".Writer!=0"
}

// The first gate competes for the writer mutex. Only after winning
// that gate can a writer stop new readers. When the lock is free
// acquisition completes in the same step as the announcement.
func (c *compiler) emitWriter(x *ssa.Call, live []spill) {
	m := c.mutex.uses[x].cell.reference()
	c.saveDepth()
	c.save(live)
	c.line("s.pc=%d;return;resume%d:", c.pc[x], c.pc[x])
	pc := c.rw.drain[x]
	c.line("if %s.Count!=0{%s.Writer=1;s.pc=%d;return};resume%d:", m, m, pc, pc)
	c.line("%s.Writer=0;%s.Count=-1", m, m)
	if c.mutex.observable && len(c.gaps) > 0 {
		c.line("acted=true")
	}
	c.restore(live)
}

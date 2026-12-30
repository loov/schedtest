package compiler

import (
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type rwMethods struct {
	owners                                          map[*cell]bool
	foreign                                         map[ssa.Instruction]int
	typ                                             types.Type
	reader                                          types.Object
	read, write, runlock, unlock, tryRead, tryWrite types.Object
	observable                                      bool
	reserve, release                                map[ssa.Instruction]int
	drain                                           map[ssa.Instruction]int
}

func rwMutexMethods(prog *ssa.Program) rwMethods {
	pkg := prog.ImportedPackage("sync")
	if pkg == nil {
		return rwMethods{}
	}
	t := pkg.Pkg.Scope().Lookup("RWMutex").Type()
	return rwMethods{
		typ: t, reader: syncMethod(t, "RLocker"),
		read: syncMethod(t, "RLock"), write: syncMethod(t, "Lock"),
		runlock: syncMethod(t, "RUnlock"), unlock: syncMethod(t, "Unlock"),
		tryRead: syncMethod(t, "TryRLock"), tryWrite: syncMethod(t, "TryLock"),
		drain: map[ssa.Instruction]int{},
	}
}

func (c *compiler) isRW(t types.Type) bool {
	return c.rw.typ != nil && types.Identical(t, c.rw.typ)
}

// Count is the reader count, or -1 while a writer holds the lock.
// An announced writer excludes new readers until the count drains.
func (c *compiler) rwStorage(v *cell) types.Type {
	field := func(name string) *types.Var { return types.NewField(0, nil, name, types.Typ[types.Int], false) }
	fields := []*types.Var{field("Count"), field("Writer")}
	if c.rw.owners[v] {
		fields = append(fields, types.NewField(0, nil, "Owners", types.NewArray(types.Typ[types.Int], int64(len(c.entries))), false))
	}
	return types.NewStruct(fields, nil)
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

func (c *compiler) acquireRW(x ssa.Instruction, use mutexUse) {
	if use.op == c.rw.read {
		c.pause(x, "RWMutex.RLock", 1)
	} else {
		c.pause(x, "RWMutex.Lock", 1)
		pc := c.newPC()
		c.rw.drain[x] = pc
		c.offers = append(c.offers, offer{x, pc, "RWMutex.Lock", 1})
		c.blocked[pc] = use.cell
	}
	c.blocked[c.pc[x]] = use.cell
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

// TryLock observes the internal writer mutex independently of the
// reader count. A writer may have reserved it before announcing, or
// reopened the lock to readers without releasing it to writers.
// In both cases Writer is negative. Only an announcement is positive.
func (c *compiler) planWriters() {
	if !c.rw.observable {
		return
	}
	c.rw.reserve = map[ssa.Instruction]int{}
	c.rw.release = map[ssa.Instruction]int{}
	add := func(x ssa.Instruction, phases map[ssa.Instruction]int) {
		pc := c.newPC()
		phases[x] = pc
		c.offers = append(c.offers, offer{x, pc, "RWMutex.writer", 1})
	}
	for _, g := range c.offers {
		if g.pc != c.pc[g.ins] {
			continue
		}
		switch c.mutex.uses[g.ins].op {
		case c.rw.write:
			add(g.ins, c.rw.reserve)
		case c.rw.tryWrite:
			add(g.ins, c.rw.reserve)
			add(g.ins, c.rw.release)
		case c.rw.unlock:
			add(g.ins, c.rw.release)
		}
	}
}

// Spill once across all phases of a writer operation. A failed
// TryLock with readers still has to release the writer mutex.
func (c *compiler) emitWriter(x *ssa.Call, live []spill) {
	use := c.mutex.uses[x]
	m := use.cell.reference()
	if c.cond.join[x] == 0 {
		c.saveDepth()
		c.save(live)
	}
	pc := c.pc[x]
	if use.op == c.rw.unlock {
		c.line("if acted{s.pc=%d;return};resume%d:", pc, pc)
	} else {
		c.line("s.pc=%d;return;resume%d:", pc, pc)
	}
	if use.op == c.rw.tryWrite {
		if bound := c.cells[x.Call.Value]; bound != nil && bound.tryReaders != "" {
			c.line("if %s{", bound.tryReaders)
			c.emitMutex(x, mutexUse{c.rw.tryRead, use.cell})
			c.line("goto finish%d}", pc)
		}
		c.line("if %s.Count<0||%s.Writer!=0{goto failed%d}", m, m, pc)
	}
	if reserve := c.rw.reserve[x]; reserve != 0 {
		c.line("%s.Writer=-1;s.pc=%d;return;resume%d:", m, reserve, reserve)
	}
	switch use.op {
	case c.rw.write:
		// Once announced the writer owns the next turn. No readers
		// means it can acquire in the same step as the announcement.
		drain := c.rw.drain[x]
		c.line("if %s.Count!=0{%s.Writer=1;s.pc=%d;return};resume%d:", m, m, drain, drain)
		c.line("%s.Writer=0;%s.Count=-1", m, m)
	case c.rw.tryWrite:
		c.line("if %s.Count==0{%s.Writer=0;%s.Count=-1;%s=true;goto finish%d}", m, m, m, c.vars[x], pc)
		release := c.rw.release[x]
		c.line("s.pc=%d;return;resume%d:%s.Writer=0", release, release, m)
		c.line("failed%d:%s=false;finish%d:", pc, c.vars[x], pc)
	case c.rw.unlock:
		c.emitUnlock(x, use, "return")
		release := c.rw.release[x]
		c.line("%s.Writer=-1;s.pc=%d;return;resume%d:%s.Writer=0", m, release, release, m)
	}
	if c.mutex.observable && len(c.gaps) > 0 {
		c.line("acted=true")
	}
	c.restore(live)
}

// A foreign unlock can remove another actor's acquisition. Once one
// release needs an owner choice, every release on that cell must check
// the actual count, including ones paired with a local acquisition.
func (c *compiler) planReaders() error {
	if len(c.rw.owners) == 0 {
		return nil
	}
	c.rw.foreign = map[ssa.Instruction]int{}
	for ins, use := range c.mutex.uses {
		if c.rw.owners[use.cell] && c.cond.join[ins] != 0 {
			return at(ins.Parent(), ins.Pos(), "condition wait on a shared reader lock")
		}
	}
	for _, x := range c.mutex.releases {
		use := c.mutex.uses[x]
		if use.op != c.rw.runlock || !c.rw.owners[use.cell] {
			continue
		}
		if c.cleanup(x.Parent()) {
			return at(x.Parent(), x.Pos(), "need a direct reader release")
		}
		pc := c.newPC()
		c.rw.foreign[x] = pc
		c.offers = append(c.offers, offer{x, pc, "RWMutex.RUnlock", 0})
	}
	return nil
}

// The setup owns any reads left over after counting the actors. Other
// readers can arrive or leave while this actor is waiting for a choice.
func (c *compiler) readerOffer(g offer) {
	m := c.mutex.uses[g.ins].cell.reference()
	c.line("case %d:n,left:=0,%s.Count", g.pc, m)
	c.line("for _,depth:=range %s.Owners{if depth>0{n++;left-=depth}}", m)
	c.line("if left>0{n++};return %q,max(1,n)", g.label)
}

// A release can pause twice. The first pause lets other actors run
// before an observable unlock. The second selects a current owner.
// Only that second resume has an owner variant.
func (c *compiler) releaseReader(x ssa.CallInstruction, live []spill) {
	use := c.mutex.uses[x]
	m := use.cell.reference()
	pc, choice := c.pc[x], c.rw.foreign[x]
	acted, park, stop := "acted", "return", "return"
	_, deferred := x.(*ssa.Defer)
	if deferred {
		acted, park, stop = "*acted", "s.exit=exit;return false", "return false"
	} else {
		c.saveDepth()
		c.save(live)
	}
	gap := acted
	if !c.mutex.observable {
		gap += "&&" + m + ".Owners[id]==0"
	}
	c.line("if %s{s.pc=%d;%s}", gap, pc, park)
	if !deferred {
		c.line("resume%d:resume%d:", pc, choice)
	}
	c.line("if s.pc!=%d&&%s.Owners[id]>0{%s.Owners[id]--}else{", choice, m, m)
	c.line("if s.pc!=%d{if %s.Count>1{s.pc=%d;%s};variant=0}", choice, m, choice, park)
	c.line("for i,n:=range %[1]s.Owners{if n!=0{if variant==0{%[1]s.Owners[i]--;break};variant--}}}", m)
	c.line("s.pc=0;%s=true", acted)
	c.emitUnlock(x, use, stop)
	if !deferred {
		c.restore(live)
	}
}

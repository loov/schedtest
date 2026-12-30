package typed

import (
	"fmt"
	"go/types"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type condOps struct {
	typ, locker                     types.Type
	create, wait, signal, broadcast types.Object
	ops                             map[ssa.Instruction]*cell
	join                            map[ssa.Instruction]int
}

func condMethods(prog *ssa.Program) condOps {
	pkg := prog.ImportedPackage("sync")
	if pkg == nil {
		return condOps{}
	}
	scope := pkg.Pkg.Scope()
	t := scope.Lookup("Cond").Type()
	return condOps{
		typ: t, locker: scope.Lookup("Locker").Type(), create: scope.Lookup("NewCond"),
		wait: syncMethod(t, "Wait"), signal: syncMethod(t, "Signal"), broadcast: syncMethod(t, "Broadcast"),
		ops: map[ssa.Instruction]*cell{}, join: map[ssa.Instruction]int{},
	}
}

func (c *compiler) newCond(label string) *cell {
	v := &cell{typ: c.cond.typ, field: fmt.Sprintf("X%d", len(c.shared)), label: label}
	c.shared = append(c.shared, v)
	_, path, _ := types.LookupFieldOrMethod(v.typ, true, nil, "L")
	v.locker = &cell{typ: c.cond.locker}
	v.members = make([]*cell, path[0]+1)
	v.members[path[0]] = v.locker
	return v
}

func (c *compiler) initCond(x *ssa.Call) bool {
	if c.cond.create == nil || x.Call.StaticCallee() == nil || x.Call.StaticCallee().Object() != c.cond.create {
		return false
	}
	mu := c.cells[x.Call.Args[0]]
	if mu == nil || !types.Identical(mu.typ, c.mutex.typ) {
		return false
	}
	v := c.newCond("Cond")
	v.locker.target = mu
	c.cells[x] = v
	return true
}

func (c *compiler) condCall(x *ssa.Call) bool {
	if len(x.Call.Args) != 1 {
		return false
	}
	v := c.cells[x.Call.Args[0]]
	if v == nil || v.locker == nil || v.locker.target == nil || !types.Identical(v.locker.target.typ, c.mutex.typ) {
		return false
	}
	switch c.callee(x).Object() {
	case c.cond.wait:
		c.gaps[x] = true
		pc := c.newPC()
		c.cond.join[x] = pc
		c.offers = append(c.offers, offer{x, pc, "Cond.Wait", 1})
		c.pause(x, "reacquire", 1)
		c.blocked[c.pc[x]] = v.locker.target
	case c.cond.signal:
		c.pause(x, "signal", 1)
	case c.cond.broadcast:
		c.pause(x, "Cond.Broadcast", 1)
		c.gaps[x] = true
	default:
		return false
	}
	c.cond.ops[x] = v
	return true
}

// A signal can arrive between the last visible action and joining
// the wait set. Spill once for both pauses. Only the second pause
// releases the mutex and makes this worker eligible for notification.
func (c *compiler) emitWait(x *ssa.Call, live []spill) {
	v := c.cond.ops[x]
	mu := v.locker.target.field
	c.saveDepth()
	c.save(live)
	join := c.cond.join[x]
	c.line("if acted{s.pc=%d;return};resume%d:", join, join)
	c.line("if !w.Shared.%s{", mu)
	c.fail(fault{text: fixed.AssertionPrefix(x.Parent(), x.Pos()) + "sync: unlock of unlocked mutex"})
	c.line("};w.Shared.%s=false;w.Shared.%s[id]=true", mu, v.field)
	c.line("s.pc=%d;return;resume%d:", c.pc[x], c.pc[x])
	c.line("w.Shared.%s=true;acted=%t", mu, c.mutex.observable)
	c.restore(live)
}

func (c *compiler) condOffer(g offer) bool {
	v := c.cond.ops[g.ins]
	if v == nil {
		return false
	}
	switch c.callee(g.ins.(*ssa.Call)).Object() {
	case c.cond.signal:
		c.line("case %d:n:=0;for _,waiting:=range w.Shared.%s{if waiting{n++}};return %q,max(n,1)", g.pc, v.field, g.label)
	case c.cond.wait:
		if g.pc == c.cond.join[g.ins] {
			return false
		}
		c.line("case %d:if w.Shared.%s[id]||w.Shared.%s{return %q,0};return %q,1", g.pc, v.field, v.locker.target.field, g.label, g.label)
	default:
		return false
	}
	return true
}

func (c *compiler) notify(x *ssa.Call, v *cell) {
	if c.callee(x).Object() == c.cond.signal {
		c.line("{skip:=variant;for i,waiting:=range w.Shared.%s{if waiting{if skip==0{w.Shared.%s[i]=false;break};skip--}}}", v.field, v.field)
	} else {
		c.line("clear(w.Shared.%s[:])", v.field)
	}
	if len(c.gaps) > 0 {
		c.line("acted=true")
	}
}

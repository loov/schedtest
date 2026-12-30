package compiler

import (
	"fmt"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type condOps struct {
	typ, locker                     types.Type
	create, wait, signal, broadcast types.Object
	ops                             map[ssa.Instruction]*cell
	join, park                      map[ssa.Instruction]int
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
		ops: map[ssa.Instruction]*cell{}, join: map[ssa.Instruction]int{}, park: map[ssa.Instruction]int{},
	}
}

func (c *compiler) newCond(label string) *cell {
	v := &cell{typ: c.cond.typ, field: fmt.Sprintf("X%d", len(c.shared)), label: label}
	c.shared = append(c.shared, v)
	c.bindLocker(v)
	return v
}

func (c *compiler) bindLocker(v *cell) {
	_, path, _ := types.LookupFieldOrMethod(v.typ, true, nil, "L")
	v.locker = &cell{typ: c.cond.locker}
	v.members = make([]*cell, path[0]+1)
	v.members[path[0]] = v.locker
}

func (c *compiler) initCond(x *ssa.Call) bool {
	if c.cond.create == nil || x.Call.StaticCallee() == nil || len(x.Call.Args) != 1 {
		return false
	}
	mu := c.cells[x.Call.Args[0]]
	switch x.Call.StaticCallee().Object() {
	case c.cond.signal, c.cond.broadcast:
		// No actor can join the wait set before setup returns.
		return mu != nil && mu.locker != nil && c.isLocker(mu.locker.target)
	case c.cond.create:
	default:
		return false
	}
	if !c.isLocker(mu) {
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
	if v == nil || v.locker == nil || !c.isLocker(v.locker.target) {
		return false
	}
	switch c.callee(x).Object() {
	case c.cond.wait:
		c.gaps[x] = true
		pc := c.newPC()
		c.cond.join[x] = pc
		c.offers = append(c.offers, offer{x, pc, "Cond.Wait", 1})
		mu := v.locker.target
		if types.Identical(mu.typ, c.mutex.typ) {
			c.pause(x, "reacquire", 1)
			c.blocked[c.pc[x]] = mu
			break
		}
		// A boxed Locker wakes before dispatching Lock. Other actors
		// can acquire the mutex between notification and that call.
		pc = c.newPC()
		c.cond.park[x] = pc
		c.offers = append(c.offers, offer{x, pc, "Cond.Wait", 1})
		use := mutexUse{c.rw.write, mu}
		if mu.reader != nil {
			use = mutexUse{c.rw.read, mu.reader}
		}
		c.mutex.uses[x] = use
		c.acquireRW(x, use)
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
// the wait set. Spill once for all phases. Joining the wait set
// releases the mutex and makes this worker eligible for notification.
func (c *compiler) emitWait(x *ssa.Call, live []spill) {
	v := c.cond.ops[x]
	c.saveDepth()
	c.save(live)
	join := c.cond.join[x]
	c.line("if acted{s.pc=%d;return};resume%d:", join, join)
	c.line("w.Shared.%s[id]=true", v.field)
	mu := v.locker.target
	switch {
	case mu.reader != nil:
		c.emitUnlock(x, mutexUse{c.rw.runlock, mu.reader}, "return")
	case c.isRW(mu.typ):
		c.emitUnlock(x, mutexUse{c.rw.unlock, mu}, "return")
	default:
		c.emitUnlock(x, mutexUse{c.mutex.unlock, mu}, "return")
	}
	if pc := c.cond.park[x]; pc != 0 {
		c.line("s.pc=%d;return;resume%d:", pc, pc)
		if mu.reader == nil {
			c.emitWriter(x, live)
			return
		}
		c.line("s.pc=%d;return;resume%d:", c.pc[x], c.pc[x])
		c.line("%s.Count++", mu.reader.reference())
	} else {
		c.line("s.pc=%d;return;resume%d:", c.pc[x], c.pc[x])
		c.line("%s=true", mu.reference())
	}
	c.line("acted=%t", c.mutex.observable)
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
		if park := c.cond.park[g.ins]; park != 0 {
			if g.pc != park {
				return false
			}
			c.line("case %d:if w.Shared.%s[id]{return %q,0};return %q,1", g.pc, v.field, g.label, g.label)
			return true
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

// A method expression takes the condition as its only argument. Check
// the thunk calls the original declaration directly before using its
// method identity for a captured callback.
func condThunk(fn *ssa.Function) bool {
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

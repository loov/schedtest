package schedtest

import (
	"fmt"

	"golang.org/x/tools/go/ssa"
)

const spawnBuiltin = "go builtin"

// child registers a thread during setup or adds it to the running scenario.
func (s *image) child(t thread) {
	if s.tracking != nil {
		s.tracking.Unknown = true
	}
	// Setup runs before scheduling and can register actors directly.
	if s.fixedEnd == 0 {
		if s.setupChildren == nil {
			s.setupChildren = make(map[int]bool)
		}
		s.setupChildren[len(s.actors)] = true
		s.entryLabels = append(s.entryLabels, t.gate)
		s.actors = append(s.actors, t)
		return
	}
	first := len(s.entryLabels)
	for i := first; i < first+s.children; i++ {
		if len(s.actors[i].frames) == 0 {
			s.actors[i] = t
			return
		}
	}
	panic(limitation(fmt.Sprintf("exceeded %d concurrent goroutines", s.children)))
}

// spawn starts a closure as a new actor with an optional WaitGroup to release
// on exit.
func (v *Executor) spawn(fn int64, args []int64, join int64) {
	if v.check || v.probe {
		panic("go in " + v.readOnly())
	}
	if fn == 0 {
		panic("go of nil func value")
	}
	t := thread{gate: "go", variants: 1, join: join}
	child := Executor{image: v.image, t: &t}
	child.invoke(fn, args...)
	v.child(t)
}

// startGo captures a go statement's arguments in the parent before launching
// its child.
func (v *Executor) startGo(c *ssa.CallCommon) {
	if c.IsInvoke() {
		fn, args := v.method(c)
		v.spawn(fn, args, 0)
		return
	}
	_, builtin := c.Value.(*ssa.Builtin)
	if builtin || cancelFunc(c.Value.Type()) || intrinsic(c.StaticCallee()) != "" || c.StaticCallee() == nil && v.stopFunc(v.eval(c.Value)) {
		v.goBuiltin(0)
		return
	}
	v.spawn(v.eval(c.Value), v.args(c.Args), 0)
}

// goBuiltin starts a child that runs the call at the current instruction
// in runBuiltin. The child keeps the operands evaluated at the launch site
// until it is selected.
func (v *Executor) goBuiltin(join int64) {
	if v.check || v.probe {
		panic("go in " + v.readOnly())
	}
	f := *v.t.top()
	f.regs = append([]int64(nil), f.regs...)
	f.defers = nil
	f.locals = nil
	f.base = 0
	v.child(thread{gate: spawnBuiltin, variants: 1, join: join, frames: []frame{f}})
}

// runBuiltin executes a go statement's built-in or modeled call in the child
// actor.
func (v *Executor) runBuiltin() {
	defer v.recoverFailure(nil)
	f := v.t.top()
	c := f.code[f.pc].(ssa.CallInstruction).Common()
	b, builtin := c.Value.(*ssa.Builtin)
	switch name := intrinsic(c.StaticCallee()); {
	case builtin:
		v.builtin(b.Name(), c.Args)
	case name == "sync.WaitGroup.Done":
		v.release(name, v.eval(c.Args[0]))
	case name == "sync.Mutex.Unlock":
		v.unlock(v.eval(c.Args[0]))
	case name == "sync.WaitGroup.Go" && v.t.join != 0:
		// WaitGroup.Go started this goroutine with a nil function, which
		// panics when it calls it. A go statement leaves join unset.
		panic(nilDereference)
	case cancelFunc(c.Value.Type()):
		var cause int64
		if len(c.Args) > 0 {
			cause = v.eval(c.Args[0])
		}
		v.cancel(v.eval(c.Value), cause)
	case c.StaticCallee() == nil && v.stopFunc(v.eval(c.Value)):
		v.stopContext(v.eval(c.Value))
	default:
		// startGo routes only the cases above here. Fail loudly if
		// the two drift apart instead of treating the call as cancel.
		panic(limitation("unsupported go call " + c.String()))
	}
	*v.t = thread{}
}

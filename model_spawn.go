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
	s.failure = fmt.Sprintf("model: exceeded %d concurrent goroutines", s.children)
}

// spawn starts a closure as a new actor with an optional WaitGroup to release
// on exit.
func (v *Executor) spawn(fn int64, args []int64, join int64) {
	if v.check || v.probe {
		panic("go in invariant")
	}
	t := thread{gate: "go", variants: 1, join: join}
	child := Executor{image: v.image, t: &t}
	child.invoke(fn, args...)
	v.child(t)
}

// startGo captures a go statement's arguments in the parent before launching
// its child.
func (v *Executor) startGo(c *ssa.CallCommon) {
	if v.check || v.probe {
		panic("go in invariant")
	}
	if c.IsInvoke() {
		fn, args := v.method(c)
		v.spawn(fn, args, 0)
		return
	}
	_, builtin := c.Value.(*ssa.Builtin)
	typ := special(c.Value.Type())
	cancel := typ == "context.CancelFunc" || typ == "context.CancelCauseFunc"
	if builtin || cancel || intrinsic(c.StaticCallee()) != "" || c.StaticCallee() == nil && v.stopFunc(v.eval(c.Value)) {
		// Retain the evaluated operands at the launch site until selected.
		f := *v.t.top()
		f.regs = append([]int64(nil), f.regs...)
		f.defers = nil
		f.locals = nil
		f.base = 0
		v.child(thread{gate: spawnBuiltin, variants: 1, frames: []frame{f}})
		return
	}
	v.spawn(v.eval(c.Value), v.args(c.Args), 0)
}

// runBuiltin executes a go statement's built-in or modeled call in the child
// actor.
func (v *Executor) runBuiltin() {
	defer func() {
		if e := recover(); e != nil {
			v.failure = fmt.Sprintf("%s: %v", v.t.site(), e)
		}
	}()
	f := v.t.top()
	c := &f.code[f.pc].(*ssa.Go).Call
	if b, ok := c.Value.(*ssa.Builtin); ok {
		v.builtin(b.Name(), c.Args)
	} else {
		switch name := intrinsic(c.StaticCallee()); name {
		case "sync.WaitGroup.Done":
			v.release(name, v.eval(c.Args[0]))
		case "sync.Mutex.Unlock":
			v.unlock(v.eval(c.Args[0]))
		default:
			if special(c.Value.Type()) == "" && v.stopFunc(v.eval(c.Value)) {
				v.stopContext(v.eval(c.Value))
				*v.t = thread{}
				return
			}
			var cause int64
			if len(c.Args) > 0 {
				cause = v.eval(c.Args[0])
			}
			v.cancel(v.eval(c.Value), cause)
		}
	}
	*v.t = thread{}
}

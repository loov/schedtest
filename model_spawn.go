package schedtest

import (
	"fmt"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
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
		if len(s.setupChildren) >= s.children {
			panic(modelruntime.Limitation(fmt.Sprintf("exceeded %d concurrent goroutines", s.children)))
		}
		if s.setupChildren == nil {
			s.setupChildren = make(map[int]bool)
		}
		s.setupChildren[len(s.actors)] = true
		s.entryLabels = append(s.entryLabels, t.gate)
		s.actors = append(s.actors, t)
		return
	}
	first := len(s.entryLabels)
	// Setup children keep their own actor numbers. Each one reserves
	// a slot at the end of the pool until it exits. No setup child
	// can start again, so the available prefix can only grow.
	end := first + s.children
	for i := range s.setupChildren {
		if len(s.actors[i].frames) > 0 {
			end--
		}
	}
	for i := first; i < end; i++ {
		if len(s.actors[i].frames) == 0 {
			s.log.start(i)
			s.actors[i] = t
			return
		}
	}
	panic(modelruntime.Limitation(fmt.Sprintf("exceeded %d concurrent goroutines", s.children)))
}

// spawn starts a closure as a new actor with an optional WaitGroup to release
// on exit.
func (v *executor) spawn(fn int64, args []int64, join int64) {
	if v.mode != inActor && v.mode != inSetup {
		panic(search.Misuse("go in " + v.mode.String()))
	}
	if fn == 0 {
		panic("go of nil func value")
	}
	t := thread{gate: "go", variants: 1, join: join}
	child := executor{image: v.image, t: &t}
	child.invoke(fn, args...)
	v.child(t)
}

// startGo captures a go statement's arguments in the parent before launching
// its child.
func (v *executor) startGo(c *ssa.CallCommon) {
	if c.IsInvoke() {
		fn, args := v.method(c)
		v.spawn(fn, args, 0)
		return
	}
	f := v.t.top()
	op := f.ops[f.pc].op
	if op != nil && !op.has(takesCallee) {
		v.goBuiltin(0)
		return
	}
	fn := v.eval(c.Value)
	if fn == 0 {
		// Go passes a func() directly to the runtime. Calls with
		// arguments or results run inside a wrapper in the child.
		if len(c.Args) != 0 || c.Signature().Results().Len() != 0 {
			v.goBuiltin(0)
			return
		}
	} else if op != nil || v.stopFunc(fn) {
		v.goBuiltin(0)
		return
	}
	v.spawn(fn, v.args(c.Args), 0)
}

// goBuiltin starts a child that runs the call at the current instruction
// in runBuiltin. The child keeps the operands evaluated at the launch site
// until it is selected.
func (v *executor) goBuiltin(join int64) {
	if v.mode != inActor && v.mode != inSetup {
		panic(search.Misuse("go in " + v.mode.String()))
	}
	f := *v.t.top()
	f.regs = append([]int64(nil), f.regs...)
	f.defers = nil
	f.locals = nil
	f.base = 0
	v.child(thread{builtin: true, gate: spawnBuiltin, variants: 1, join: join, frames: []frame{f}})
}

// runBuiltin executes a go statement's modeled call in the child actor. A call
// without an operation of its own is a nil call in a wrapper or the stop
// function of context.AfterFunc, see startGo.
func (v *executor) runBuiltin() {
	defer v.recoverFailure(nil)
	f := v.t.top()
	if v.t.join != 0 {
		// WaitGroup.Go started this goroutine with a nil function, which
		// panics when it calls it. A go statement leaves join unset.
		panic(nilDereference)
	}
	c := f.code[f.pc].(ssa.CallInstruction).Common()
	op := f.ops[f.pc].op
	if op == nil {
		notNil(v.eval(c.Value))
		op = intrinsics["context.stop"]
	}
	if _, out := v.operate(op, op.gap, c, v.operands(op, c)); out != finished {
		if out == stopped && op.is("context.cancel") {
			return
		}
		panic(modelruntime.Limitation("internal error: a goroutine cannot start with " + op.name))
	}
	*v.t = thread{}
}

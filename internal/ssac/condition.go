package ssac

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// The mutex and the condition have distinct slots. Only the set of
// actors awaiting notification changes in the condition slot.
type condition struct {
	field, mutex int
	mode         lockMode
	site         ssa.Instruction
}

type condKind uint8

const (
	condWait condKind = iota
	condEntry
	condPark
	condSignal
	condBroadcast
)

type condOp struct {
	*condition
	kind      condKind
	gap       bool
	selectGap bool
}

// A predicate cannot operate on its condition. Preserve the position
// of the call for diagnostics without adding a wait or signal gate.
type readOnlyCondition struct{ ssa.Instruction }

func (*readOnlyCondition) Operands(dst []*ssa.Value) []*ssa.Value { return dst }

func newCond(call *ssa.Call) bool {
	fn, ok := call.Call.Value.(*ssa.Function)
	return ok && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "sync" && fn.Object() != nil && fn.Pkg.Pkg.Scope().Lookup("NewCond") == fn.Object()
}

// A condition stored by value in a record has no constructor call.
// Only the setup assignment to sync.Cond.L may select its locker.
func condLocker(v ssa.Value) bool {
	addr, ok := v.(*ssa.FieldAddr)
	if !ok {
		return false
	}
	ptr, ok := types.Unalias(addr.X.Type()).(*types.Pointer)
	if !ok || !syncType(ptr.Elem(), "Cond") {
		return false
	}
	_, path, _ := types.LookupFieldOrMethod(ptr, false, nil, "L")
	return len(path) == 1 && path[0] == addr.Field
}

func (s *setup) initCond(x *ssa.Store, c *condition) {
	locker := x.Val
	if syncType(s.types[c.field], "Cond") {
		if !condLocker(x.Addr) || c.mutex >= 0 {
			fail(s.root, x, "need one locker assignment per condition field")
		}
	} else {
		call, ok := x.Val.(*ssa.Call)
		// One store site can run more than once in a setup loop. Track
		// the specialized constructor as well as the destination cell.
		if !ok || !newCond(call) || c.mutex >= 0 || s.condInit[call] {
			fail(s.root, x, "need one fresh sync.NewCond per setup cell")
		}
		s.condInit[call] = true
		locker = call.Call.Args[0]
	}
	box, ok := locker.(*setupLocker)
	if !ok {
		fail(s.root, x, "need a setup mutex for the condition")
	}
	c.mutex, c.mode = box.field, box.mode
}

func (p *expansion) condHandle(v ssa.Value, c *condition) {
	if p.handles == nil {
		p.handles = map[ssa.Value]*condition{}
	}
	p.handles[v] = c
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

// Bind loads of the immutable receiver during call expansion. A helper
// can pass it on, but only a direct operation may consume it.
func (p *expansion) condCall(x *ssa.Call) bool {
	if len(x.Call.Args) != 1 {
		return false
	}
	v := x.Call.Args[0]
	c := p.handles[v]
	if c == nil {
		return false
	}
	if f, ok := p.bound[x.Call.Value].(*ssa.Function); ok && condThunk(f) {
		bound := *x
		bound.Call.Value = f
		x = &bound
	}
	op := &condOp{condition: c}
	switch {
	case method(x, v, "Wait"):
		op.kind = condWait
	case method(x, v, "Signal"):
		op.kind = condSignal
	case method(x, v, "Broadcast"):
		op.kind = condBroadcast
	default:
		return false
	}
	if p.predicate {
		p.code = append(p.code, &readOnlyCondition{x})
		return true
	}
	if p.end == 0 {
		fail(p.fn, x, "condition operation in invariant")
	}
	if p.cond == nil {
		p.cond = map[ssa.Instruction]*condOp{}
	}
	if op.kind == condWait {
		// A prior operation may require a scheduling gap before joining
		// the wait list. A signal in this interval must still be lost.
		entry := *x
		p.cond[&entry] = &condOp{condition: c, kind: condEntry}
		p.code = append(p.code, &entry)
	}
	if op.kind == condWait && c.mode != plainLock {
		// A boxed Locker wakes from Cond.Wait before calling Lock.
		// Give each phase a PC at the original call site. A plain
		// Mutex waits for notification and ownership in one step.
		park := *x
		p.cond[&park] = &condOp{condition: c, kind: condPark}
		p.code = append(p.code, &park)
	}
	p.cond[x] = op
	p.code = append(p.code, x)
	return true
}

// A successful Wait always returns holding the mutex. The last call
// before this back edge must yield at Wait.
// A loop with other lock operations needs the full ownership proof.
func (b *body) waitLoop(edge backEdge) bool {
	if len(b.loops) != 1 || !edge.head.Dominates(edge.tail) {
		return false
	}
	ins := edge.from.Instrs
	if len(ins) < 2 {
		return false
	}
	_, jump := ins[len(ins)-1].(*ssa.Jump)
	op := b.cond[ins[len(ins)-2]]
	if !jump || op == nil || op.kind != condWait {
		return false
	}
	stable := true
	edge.walk(func(block *ssa.BasicBlock) {
		for _, ins := range block.Instrs {
			if b.mutex[ins] != nil {
				stable = false
			}
		}
	})
	return stable
}

type activity uint8

const (
	quietStep activity = 1 << iota
	actedStep
	selectedStep
	unknownStep = quietStep | actedStep
)

// Merge the possible scheduling states at joins and loop headers.
// A lock acquisition can reset a mixed state before the next wait.
// Each block can gain each possible incoming state at most once.
func (b *body) planNotifications(tryLocks bool) {
	in := map[*ssa.BasicBlock]activity{b.blocks[0]: quietStep}
	for changed := true; changed; {
		changed = false
		for _, block := range b.blocks {
			state := in[block]
			if state == 0 {
				continue
			}
			for _, ins := range block.Instrs {
				if !b.omit[ins] {
					state = b.activityAfter(ins, state, tryLocks)
				}
			}
			for _, succ := range block.Succs {
				if state&^in[succ] != 0 {
					in[succ] |= state
					changed = true
				}
			}
		}
	}
}

// A broadcast following another notification gives other actors a
// chance to run first. At a join, insert the gap only if all incoming
// paths require it. Wait still needs a quiet path to release the lock.
func (b *body) activityAfter(ins ssa.Instruction, state activity, tryLocks bool) activity {
	// An atomic operation or a resumed SharedMemory access can require
	// a gap before a condition operation or timer control.
	if _, memory := b.memory[ins]; memory || b.atomic[ins] != nil {
		return actedStep
	}
	if tm := b.timer[ins]; tm != nil {
		if op := b.timerChanges[ins]; op != nil {
			if state != quietStep && state != actedStep {
				fail(b.fn, ins, "ambiguous scheduling gap before timer control")
			}
			op.gap = state == actedStep
			return actedStep
		}
		if ins == tm.start {
			return actedStep
		}
		if u, ok := ins.(*ssa.UnOp); ok && u.Op == token.ARROW {
			return actedStep
		}
		return state
	}
	if x, ok := ins.(*ssa.Call); ok {
		if b.builtins[x] != nil && builtin(x) == "close" {
			return actedStep
		}
		switch b.clockOps[x] {
		case noClockOp:
			if b.actorMethod(x, "Step") || b.actorMethod(x, "Choose") || b.actorMethod(x, "ChooseNamed") {
				return quietStep
			}
		case nowOp, sinceOp, untilOp:
			return actedStep
		default:
			return state
		}
	}
	if op := b.cond[ins]; op != nil {
		switch op.kind {
		case condEntry:
			if state == selectedStep && len(b.loops) == 0 {
				b.selectGaps, op.selectGap, op.gap = true, true, true
				return quietStep
			}
			if state != quietStep && state != actedStep {
				fail(b.fn, ins, "ambiguous scheduling gap before wait")
			}
			op.gap = state == actedStep
			return quietStep
		case condWait, condPark:
			if state != quietStep {
				fail(b.fn, ins, "condition wait may need a preceding scheduling gap")
			}
			if tryLocks && op.kind == condWait {
				return actedStep
			}
			return quietStep
		case condBroadcast:
			if state != quietStep && state != actedStep {
				fail(b.fn, ins, "ambiguous scheduling gap before broadcast")
			}
			op.gap = state == actedStep
		}
		return actedStep
	}
	if op := b.mutex[ins]; op != nil {
		// TryLock also exposes successful acquisitions, including
		// the reacquisition performed by a condition wait above.
		if op.release || tryLocks {
			return actedStep
		}
		return quietStep
	}
	// A nonblocking select cannot be the waiting partner of a
	// handoff. Its result tells us if this step observed anything.
	if comm := b.comm[ins]; comm != nil && comm.receiveOrDefault() {
		return selectedStep
	}
	if v, ok := ins.(ssa.Value); ok && b.results[v] != nil {
		return state
	}
	switch x := ins.(type) {
	case *ssa.Extract:
		if channelTuple(x.Tuple) {
			return state
		}
	case *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.BinOp, *ssa.Convert, *ssa.Store, *ssa.FieldAddr, *ssa.IndexAddr:
		return state
	case *ssa.UnOp:
		if x.Op != token.ARROW {
			return state
		}
	}
	return unknownStep
}

func (op *condOp) lock() *mutexOp {
	return &mutexOp{field: op.mutex, mode: op.mode}
}

func (op *condOp) parks() bool {
	return op.kind == condPark || op.kind == condWait && op.mode == plainLock
}

func (e *emitter) offerCond(b *body, g gate, op *condOp) {
	if op.kind == condEntry || op.kind == condBroadcast {
		e.line("case %d:return %q,1", g.pc, g.label)
	} else if op.kind == condSignal {
		e.line("case %d:n:=0;for _,waiting:=range s.W%d {if waiting{n++}};return %q,max(1,n)", g.pc, op.field, g.label)
	} else if op.kind == condPark {
		e.line("case %d:if s.W%d[id]{return %q,0};return %q,1", g.pc, op.field, g.label, g.label)
	} else if op.mode != plainLock {
		e.offerMutex(b, g, op.lock())
	} else {
		e.line("case %d:if s.W%d[id] || s.W%d{return %q,0};return %q,1", g.pc, op.field, op.mutex, g.label, g.label)
	}
}

func (e *emitter) parkWait(g *gate, op *condOp) {
	g.write |= 1 << op.field
	e.line("s.W%d[c.Actor]=true", op.field)
	e.releaseMutex(g, op.lock())
}

func (e *emitter) emitCond(g *gate, op *condOp) {
	switch op.kind {
	case condPark:
		g.read |= 1 << op.field
	case condWait:
		if op.mode == plainLock {
			g.read |= 1 << op.field
		}
		e.acquireMutex(g, op.lock())
	case condSignal:
		// Count by actor index at resume, including waiters that arrived
		// after Signal parked. With no waiter the only variant does nothing.
		g.read |= 1 << op.field
		g.write |= 1 << op.field
		e.line("{skip:=c.Variant;for i,waiting:=range s.W%d{if waiting{if skip==0{s.W%d[i]=false;break};skip--}}}", op.field, op.field)
	case condBroadcast:
		g.write |= 1 << op.field
		e.line("clear(s.W%d[:])", op.field)
	}
}

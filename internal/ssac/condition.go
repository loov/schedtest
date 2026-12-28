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
	site         ssa.Instruction
}

type condKind uint8

const (
	condWait condKind = iota
	condSignal
	condBroadcast
)

type condOp struct {
	*condition
	kind condKind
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
	box, ok := locker.(*ssa.MakeInterface)
	if !ok {
		fail(s.root, x, "need an explicit condition locker")
	}
	id, ok := s.fields[box.X]
	if !ok || !isMutex(s.types[id]) {
		fail(s.root, x, "need a setup mutex for the condition")
	}
	c.mutex = id
}

func (p *expansion) condHandle(v ssa.Value, c *condition) {
	if p.handles == nil {
		p.handles = map[ssa.Value]*condition{}
	}
	p.handles[v] = c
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
	p.cond[x] = op
	p.code = append(p.code, x)
	return true
}

// A successful Wait always returns holding the mutex. The last call
// before this back edge must yield and clear the model's acted bit.
// checkLoops also excludes changes to lock ownership within the loop.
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
	return jump && op != nil && op.kind == condWait
}

// Wait and Broadcast need an extra scheduling point after a visible
// operation. Accept only paths known to reach them without that gap.
func (b *body) quietAfter(ins ssa.Instruction, quiet bool) bool {
	if op := b.cond[ins]; op != nil {
		if op.kind != condSignal && !quiet {
			fail(b.fn, ins, "condition operation may need a preceding scheduling gap")
		}
		return op.kind == condWait
	}
	if op := b.mutex[ins]; op != nil && !op.release {
		return true
	}
	switch x := ins.(type) {
	case *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.BinOp, *ssa.Convert, *ssa.Store, *ssa.FieldAddr, *ssa.IndexAddr:
		return quiet
	case *ssa.UnOp:
		return quiet && x.Op != token.ARROW
	}
	return false
}

func (e *emitter) offerCond(g gate, op *condOp) {
	if op.kind == condSignal {
		e.line("case %d:n:=0;for _,waiting:=range s.W%d {if waiting{n++}};return %q,max(1,n)", g.pc, op.field, g.label)
	} else {
		e.line("case %d:if s.W%d[id] || s.W%d{return %q,0};return %q,1", g.pc, op.field, op.mutex, g.label, g.label)
	}
}

func (e *emitter) parkWait(g *gate, op *condOp) {
	g.write |= 1<<op.mutex | 1<<op.field
	e.line("s.W%d=false;s.W%d[c.Actor]=true", op.mutex, op.field)
}

func (e *emitter) emitCond(g *gate, op *condOp) {
	switch op.kind {
	case condWait:
		g.read |= 1<<op.mutex | 1<<op.field
		g.write |= 1 << op.mutex
		e.line("s.W%d=true", op.mutex)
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

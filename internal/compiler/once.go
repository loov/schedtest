package compiler

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

func isOnce(t types.Type) bool { return syncType(t, "Once") }

// Enter is a gate with a boolean result. Only the first caller takes
// the true branch. While that caller is suspended the other callers
// cannot pass the gate. Finish runs on the callback's return edge.
type onceEnter struct {
	*ssa.Call
	field int
}

func (*onceEnter) Type() types.Type                       { return types.Typ[types.Bool] }
func (*onceEnter) Operands(dst []*ssa.Value) []*ssa.Value { return dst }

type onceFinish struct {
	ssa.Instruction
	field int
}

func (*onceFinish) Operands(dst []*ssa.Value) []*ssa.Value { return dst }

// Inline the initializer into its own branch so its ordinary gates,
// liveness, frame slots and access masks still apply.
func (p *expansion) onceCall(call *ssa.Call) bool {
	args := call.Call.Args
	if len(args) != 2 {
		return false
	}
	id, ok := p.captures[args[0]]
	if !ok || !isOnce(p.e.types[id]) || !method(call, args[0], "Do") {
		return false
	}
	if p.end == 0 || p.e.lanes != nil || p.e.locks.SyncState {
		fail(p.fn, call, "need an actor Once without lane or contract observations")
	}
	f := args[1]
	fn, _ := f.(*ssa.Function)
	if c := p.closures[f]; c != nil {
		fn = c.Fn.(*ssa.Function)
	}
	c := *call
	c.Call = ssa.CallCommon{Value: f}
	if fn == nil || !p.helper(&c, fn) || len(fn.Blocks) == 0 || fn.Signature.Results().Len() != 0 {
		fail(p.fn, call, "need a known Once initializer")
	}

	head := p.block
	enter := &onceEnter{call, id}
	p.code = append(p.code, enter, &ssa.If{Cond: enter})
	p.finish()
	arm, done := &ssa.BasicBlock{}, &ssa.BasicBlock{}
	connect(head, arm)
	connect(head, done)
	p.start(arm)
	begin := len(p.code)
	p.inline(&c, fn)
	for _, ins := range p.code[begin:] {
		if !p.onceInstruction(ins) {
			fail(fn, ins, "need a returning Once initializer with scalar, atomic or step operations")
		}
	}
	p.code = append(p.code, &onceFinish{call, id}, &ssa.Jump{})
	connect(p.block, done)
	p.finish()
	p.start(done)
	return true
}

// A panic must also finish the Once on its way out. Until unwind
// supports that edge, only accept total operations after expansion.
func (p *expansion) onceInstruction(ins ssa.Instruction) bool {
	switch x := ins.(type) {
	case *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.Convert:
		return true
	case *ssa.UnOp:
		return x.Op == token.MUL && scalar(x.Type())
	case *ssa.Store:
		return scalar(x.Val.Type())
	case *ssa.BinOp:
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ, token.LSS, token.GTR, token.LEQ, token.GEQ:
			return !concatenates(x)
		}
	case *ssa.Call:
		return p.actorMethod(x, "Step") || p.e.atomicCall(x, p.captures) != nil
	}
	return false
}

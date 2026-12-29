package ssac

import (
	"fmt"
	"go/token"
	"go/types"
	"runtime"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// IsNilPanic reports whether the operand is a constant nil interface.
// An interface holding a typed nil has a different panic payload.
// Only consume a change of interface used by this panic alone.
func IsNilPanic(x *ssa.Panic) bool {
	if !x.Pos().IsValid() {
		return false
	}
	v := x.X
	if change, ok := v.(*ssa.ChangeInterface); ok && onlyUser(change) == x {
		v = change.X
	}
	c, ok := v.(*ssa.Const)
	if !ok || !c.IsNil() {
		return false
	}
	_, ok = c.Type().Underlying().(*types.Interface)
	return ok
}

// NilPanicOperand checks that this conversion feeds only a nil panic.
func NilPanicOperand(x *ssa.ChangeInterface) bool {
	dst, ok := onlyUser(x).(*ssa.Panic)
	return ok && IsNilPanic(dst)
}

func (b *body) recordNilPanic(x *ssa.Panic) {
	if b.faults == nil {
		b.faults = make(map[ssa.Instruction]ssa.Instruction)
	}
	b.faults[x] = x
}

func mayShiftNegative(x *ssa.BinOp) bool {
	if x.Op != token.SHL && x.Op != token.SHR {
		return false
	}
	if t, ok := x.Y.Type().Underlying().(*types.Basic); ok && t.Info()&types.IsUnsigned != 0 {
		return false
	}
	_, nonnegative := staticIndex(x.Y)
	return !nonnegative
}

// Only addresses of known storage are non-nil. A register may hold
// nil after a branch, a helper return or a load from a map or array.
// The backing set used for memory effects excludes nil by design.
func (b *body) needsNilCheck(v ssa.Value) bool {
	if b.end == 0 {
		return false // checks do not unwind actor frames
	}
	if _, ok := b.captures[v]; ok || b.views[v] != nil {
		return false
	}
	switch x := v.(type) {
	case *ssa.Alloc, *ssa.FreeVar, *ssa.Global, *ssa.IndexAddr, *ssa.FieldAddr:
		return false
	case *ssa.UnOp:
		if view := b.views[x.X]; view != nil && view.id < 0 {
			return false
		}
	}
	return true
}

func (e *emitter) planFaults(b *body) {
	for _, ins := range b.code {
		switch x := ins.(type) {
		case *ssa.UnOp:
			if x.Op != token.MUL || !b.needsNilCheck(x.X) {
				continue
			}
		case *ssa.Store:
			if !b.needsNilCheck(x.Addr) {
				continue
			}
		case *ssa.FieldAddr:
			if !b.needsNilCheck(x.X) {
				continue
			}
		case *ssa.IndexAddr:
			budget := 32
			if b.end == 0 || b.within(x.Index, e.minLength(b, x.X, &budget)) {
				continue
			}
		case *ssa.BinOp:
			if !mayDivideByZero(x) && !mayShiftNegative(x) {
				continue
			}
			if b.end == 0 || !wordType(x.Type().Underlying()) {
				fail(b.fn, x, "need a safe operand or an integer actor operation")
			}
		default:
			continue
		}
		if b.guards == nil {
			b.guards = make(map[ssa.Instruction]bool)
		}
		b.guards[ins] = true
	}
}

// A fault with pending defers needs a real edge for liveness, lock
// ownership and the effects of each scheduling point. The failure arm
// unwinds the same registrations as an explicit panic.
// Keep the original SSA instruction for the location and operands.
func (b *body) splitFault(block *ssa.BasicBlock, op ssa.Instruction) (*ssa.If, *ssa.BasicBlock, *ssa.BasicBlock) {
	branch, exit := &ssa.If{}, &ssa.Panic{}
	if b.faults == nil {
		b.faults = make(map[ssa.Instruction]ssa.Instruction)
	}
	b.faults[branch], b.faults[exit] = op, op
	delete(b.guards, op)
	failed := &ssa.BasicBlock{Preds: []*ssa.BasicBlock{block}, Instrs: []ssa.Instruction{exit}}
	next := &ssa.BasicBlock{Preds: []*ssa.BasicBlock{block}, Succs: block.Succs}
	for _, succ := range next.Succs {
		succ.Preds[slices.Index(succ.Preds, block)] = next
	}
	for i := range b.loops {
		if b.loops[i].from == block {
			b.loops[i].from = next
		}
	}
	block.Succs = []*ssa.BasicBlock{failed, next}
	return branch, failed, next
}

func faultCondition(op ssa.Instruction, arg func(ssa.Value) string) string {
	switch x := op.(type) {
	case *ssa.UnOp:
		return arg(x.X) + "==nil"
	case *ssa.FieldAddr:
		return arg(x.X) + "==nil"
	case *ssa.Store:
		return arg(x.Addr) + "==nil"
	case *ssa.IndexAddr:
		i, n := indexOperands(x, arg)
		return fmt.Sprintf("uint64(%s)>=uint64(%s)", i, n)
	case *ssa.BinOp:
		if mayShiftNegative(x) {
			return runtimeOperand(x.Y, arg) + "<0"
		}
		return runtimeOperand(x.Y, arg) + "==0"
	}
	panic("unknown fault")
}

// Without a pending defer the fault can end the step immediately.
func (e *emitter) guardFault(b *body, op ssa.Instruction, arg func(ssa.Value) string) {
	e.line("if %s{", faultCondition(op, arg))
	e.emitFault(b, op, arg)
	e.line("}")
}

func (e *emitter) emitFault(b *body, op ssa.Instruction, arg func(ssa.Value) string) {
	prefix := fmt.Sprintf("%s %s: runtime error: ", site(op.Parent(), op.Pos()), op.Parent().Name())
	switch x := op.(type) {
	case *ssa.Panic:
		text := fmt.Sprintf("%s %s: %s", site(x.Parent(), x.Pos()), x.Parent().Name(), new(runtime.PanicNilError).Error())
		e.line("s.Panic=@st.NewModelPanic(%q,%q)", text, "*runtime.PanicNilError")
	case *ssa.IndexAddr:
		i, n := indexOperands(x, arg)
		e.line("{text:=%q+@fmt.Sprint(%s)+\"]\"", prefix+"index out of range [", i)
		e.line("if %s>=0{text+=\" with length \"+@fmt.Sprint(%s)}", i, n)
		e.line("s.Panic=@st.NewModelPanic(text,\"runtime.boundsError\")}")
	case *ssa.Store, *ssa.UnOp, *ssa.FieldAddr:
		e.line("s.Panic=@st.NewModelPanic(%q,%q)", prefix+"invalid memory address or nil pointer dereference", "runtime.errorString")
	case *ssa.BinOp:
		why := "integer divide by zero"
		if mayShiftNegative(x) {
			why = "negative shift amount"
		}
		e.line("s.Panic=@st.NewModelPanic(%q,\"runtime.errorString\")", prefix+why)
	}
	e.line("*f=@frame%sSSA{PC:-1};return", b.suffix)
}

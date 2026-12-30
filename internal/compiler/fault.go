package compiler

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
func (e *emitter) needsNilCheck(b *body, v ssa.Value, budget *int) bool {
	if b.end == 0 {
		return false // checks do not unwind actor frames
	}
	if *budget == 0 {
		return true
	}
	*budget--
	if result := b.results[v]; result != nil {
		return e.needsNilCheck(b, result, budget)
	}
	if _, ok := b.captures[v]; ok || b.views[v] != nil {
		return false
	}
	switch x := v.(type) {
	case *ssa.Alloc, *ssa.FreeVar, *ssa.Global, *ssa.IndexAddr, *ssa.FieldAddr:
		return false
	case *returnSlot:
		if len(x.inputs) == 0 {
			return true
		}
		for _, input := range x.inputs {
			if e.needsNilCheck(b, input, budget) {
				return true
			}
		}
		return false
	case *ssa.UnOp:
		if view := b.views[x.X]; view != nil {
			// The initial view names setup storage. Every write to a
			// mutable view must preserve that non-nil guarantee.
			if view.id >= 0 {
				for _, other := range e.groups {
					for _, store := range other.stores {
						if other.views[store.Addr] == view && e.needsNilCheck(other, store.Val, budget) {
							return true
						}
					}
				}
			}
			return false
		}
	}
	return true
}

// IsMakeSlice recognizes the allocation and slice that go/ssa emits for
// make([]T, n, constant). A bad length raises a make fault in both forms.
func IsMakeSlice(x *ssa.Slice) bool {
	a, ok := x.X.(*ssa.Alloc)
	return ok && x.Pos().IsValid() && a.Pos() == x.Pos() && x.High != nil
}

func makeBounds(ins ssa.Instruction) (n ssa.Value, capacity int) {
	switch x := ins.(type) {
	case *ssa.MakeSlice:
		c, ok := staticIndex(x.Cap)
		if !ok {
			fail(x.Parent(), x, "need fixed allocation capacity")
		}
		return x.Len, c
	case *ssa.Slice:
		if IsMakeSlice(x) {
			return x.High, int(indexedArray(x.X.Type()).Len())
		}
	}
	return nil, 0
}

func (e *emitter) planFaults(b *body) {
	needsNilCheck := func(v ssa.Value) bool {
		budget := 128
		return e.needsNilCheck(b, v, &budget)
	}
	for _, ins := range b.code {
		switch x := ins.(type) {
		case *ssa.UnOp:
			if x.Op != token.MUL || !needsNilCheck(x.X) {
				continue
			}
		case *ssa.Store:
			if !needsNilCheck(x.Addr) {
				continue
			}
		case *ssa.FieldAddr:
			if !needsNilCheck(x.X) {
				continue
			}
		case *ssa.MakeSlice, *ssa.Slice:
			n, capacity := makeBounds(ins)
			if n == nil {
				if e.safeSlice(b, ins.(*ssa.Slice)) {
					continue
				}
			} else if b.within(n, capacity+1) {
				continue
			}
			if b.end == 0 {
				fail(b.fn, ins, "dynamic slice bounds in a check")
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
	case *ssa.MakeSlice, *ssa.Slice:
		n, capacity := makeBounds(op)
		if n == nil {
			return sliceOperands(op.(*ssa.Slice), arg).invalid()
		}
		return fmt.Sprintf("uint64(%s)>%d", runtimeOperand(n, arg), capacity)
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
	where := fmt.Sprintf("%s %s: ", site(op.Parent(), op.Pos()), op.Parent().Name())
	prefix := where + "runtime error: "
	switch x := op.(type) {
	case *ssa.Panic:
		text := fmt.Sprintf("%s %s: %s", site(x.Parent(), x.Pos()), x.Parent().Name(), new(runtime.PanicNilError).Error())
		e.line("s.Panic=@st.NewModelPanic(%q,%q)", text, "*runtime.PanicNilError")
	case *ssa.MakeSlice, *ssa.Slice:
		n, capacity := makeBounds(op)
		if n == nil {
			x := op.(*ssa.Slice)
			e.line("s.Panic=%s", sliceOperands(x, arg).panicExpr(x, where))
			break
		}
		e.line("s.Panic=%s", makeSlicePanic(op.(ssa.Value), where, runtimeOperand(n, arg), capacity))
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

func makeSlicePanic(op ssa.Value, where, n string, capacity int) string {
	elem := op.Type().Underlying().(*types.Slice).Elem()
	size := types.SizesFor("gc", runtime.GOARCH).Sizeof(elem)
	return Fragment("@st.MakeSlicePanic(%q,int64(%s),%d,%d)", where, n, capacity, size)
}

// SliceGuard emits the failure condition and panic for a view whose
// length and capacity are known at compile time. Operands must be
// runtime values so unsigned bounds keep all of their bits.
func SliceGuard(x *ssa.Slice, length, capacity int, operand func(ssa.Value) string) (condition, failure string) {
	where := AssertionPrefix(x.Parent(), x.Pos())
	if IsMakeSlice(x) {
		n := operand(x.High)
		return fmt.Sprintf("uint64(%s)>%d", n, capacity), makeSlicePanic(x, where, n, capacity)
	}
	_, slice := x.X.Type().Underlying().(*types.Slice)
	r := sliceBounds{high: fmt.Sprint(length), limit: fmt.Sprint(capacity), capacity: slice}.bind(x, operand)
	return r.invalid(), r.panicExpr(x, where)
}

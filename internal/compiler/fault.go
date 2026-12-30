package compiler

import (
	"fmt"
	"go/types"
	"runtime"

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

// IsMakeSlice recognizes the allocation and slice that go/ssa emits for
// make([]T, n, constant). A bad length raises a make fault in both forms.
func IsMakeSlice(x *ssa.Slice) bool {
	a, ok := x.X.(*ssa.Alloc)
	return ok && x.Pos().IsValid() && a.Pos() == x.Pos() && x.High != nil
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

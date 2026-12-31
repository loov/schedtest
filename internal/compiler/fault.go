package compiler

import (
	"fmt"
	"go/types"
	"runtime"

	"golang.org/x/tools/go/ssa"
)

type sliceBounds struct {
	low, high, most, limit string
	capacity, three        bool
}

func (r sliceBounds) bind(x *ssa.Slice, operand func(ssa.Value) string) sliceBounds {
	r.low, r.most = "0", r.limit
	if x.Low != nil {
		r.low = operand(x.Low)
	}
	if x.High != nil {
		r.high = operand(x.High)
	}
	if x.Max != nil {
		r.three = true
		r.most = operand(x.Max)
	}
	return r
}

func (r sliceBounds) invalid() string {
	// Negative signed bounds become larger than any legal capacity.
	test := fmt.Sprintf("uint64(%s)>uint64(%s)||uint64(%s)>uint64(%s)", r.high, r.most, r.low, r.high)
	if r.three {
		test = fmt.Sprintf("uint64(%s)>uint64(%s)||", r.most, r.limit) + test
	}
	return test
}

func (r sliceBounds) panicExpr(x *ssa.Slice, where string) string {
	bound := func(v ssa.Value, value string) string {
		unsigned := v != nil && v.Type().Underlying().(*types.Basic).Info()&types.IsUnsigned != 0
		return Fragment("@st.SliceBound(int64(%s),%t)", value, unsigned)
	}
	return Fragment("@st.SlicePanic(%q,%s,%s,%s,int64(%s),%t,%t)", where,
		bound(x.Low, r.low), bound(x.High, r.high), bound(x.Max, r.most), r.limit, r.capacity, r.three)
}

// IsNilPanic reports whether the operand is a constant nil interface.
// An interface holding a typed nil has a different panic payload.
// Only consume a change of interface used by this panic alone.
func IsNilPanic(x *ssa.Panic) bool {
	if !x.Pos().IsValid() {
		return false
	}
	v := x.X
	if change, ok := v.(*ssa.ChangeInterface); ok && singleUser(change) == x {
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
	dst, ok := singleUser(x).(*ssa.Panic)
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

// sliceGuard emits the failure condition and panic for a view whose
// length and capacity are known at compile time. Operands must be
// runtime values so unsigned bounds keep all of their bits.
func sliceGuard(x *ssa.Slice, length, capacity int, operand func(ssa.Value) string) (condition, failure string) {
	where := AssertionPrefix(x.Parent(), x.Pos())
	if IsMakeSlice(x) {
		n := operand(x.High)
		return fmt.Sprintf("uint64(%s)>%d", n, capacity), makeSlicePanic(x, where, n, capacity)
	}
	_, slice := x.X.Type().Underlying().(*types.Slice)
	r := sliceBounds{high: fmt.Sprint(length), limit: fmt.Sprint(capacity), capacity: slice}.bind(x, operand)
	return r.invalid(), r.panicExpr(x, where)
}

package compiler

import (
	"fmt"
	"go/types"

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

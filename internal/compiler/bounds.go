package compiler

import (
	"fmt"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// Prove a nonnegative index below limit. Reduce a scaled choice to
// the range of its operand without multiplying the bounds themselves.
// Require int arithmetic so a smaller integer cannot wrap to negative.
func (b *body) within(v ssa.Value, limit int) bool {
	if limit <= 0 {
		return false
	}
	if i, ok := staticIndex(v); ok {
		return i < limit
	}
	if b.index[v] {
		return b.end <= limit
	}
	switch x := v.(type) {
	case *ssa.Call:
		if b.actorMethod(x, "Choose") {
			n, ok := staticIndex(x.Call.Args[2])
			return ok && n > 0 && n <= limit
		}
		if b.actorMethod(x, "ChooseNamed") {
			n := len(b.named[x.Call.Args[2]])
			return n > 0 && n <= limit
		}
	case *ssa.BinOp:
		if x.Type() != types.Typ[types.Int] {
			return false
		}
		if x.Op == token.SUB {
			// A reverse traversal k-i stays in [0,k] for 0 <= i <= k.
			k, ok := staticIndex(x.X)
			return ok && k < limit && b.within(x.Y, k+1)
		}
		k, ok := staticIndex(x.Y)
		if !ok {
			return false
		}
		switch x.Op {
		case token.MUL:
			return k > 0 && b.within(x.X, 1+(limit-1)/k)
		case token.ADD:
			return k < limit && b.within(x.X, limit-k)
		}
	}
	return false
}

// An SSA index takes a pointer to an array or a slice. Both the
// pointer and its element may be aliases in case inputs.
func indexedArray(t types.Type) *types.Array {
	ptr, ok := t.Underlying().(*types.Pointer)
	if !ok {
		return nil
	}
	a, _ := ptr.Elem().Underlying().(*types.Array)
	return a
}

// Only use lengths guaranteed on reaching the index. A capacity or
// the largest possible backing is not a lower bound. Stop at cycles
// and long chains of stores and emit the runtime check instead.
func (e *emitter) minLength(b *body, v ssa.Value, budget *int) int {
	if *budget == 0 {
		return 0
	}
	*budget--
	if a := indexedArray(v.Type()); a != nil {
		return int(a.Len())
	}
	switch x := v.(type) {
	case *ssa.UnOp:
		if h := b.views[x.X]; h != nil && !h.element && !h.array {
			n := h.high - h.low
			if h.id >= 0 {
				for _, other := range e.groups {
					for _, store := range other.stores {
						if other.views[store.Addr] == h {
							n = min(n, e.minLength(other, store.Val, budget))
						}
					}
				}
			}
			return n
		}
	case *ssa.MakeSlice:
		if n, ok := staticIndex(x.Len); ok {
			return n
		}
	case *ssa.Slice:
		// In a successful slice x[i+a:i+b] both endpoints are
		// nonnegative and their difference is b-a.
		lo, lok := x.Low.(*ssa.BinOp)
		hi, hik := x.High.(*ssa.BinOp)
		if lok && hik && lo.Op == token.ADD && hi.Op == token.ADD && lo.X == hi.X {
			a, aok := staticIndex(lo.Y)
			c, cok := staticIndex(hi.Y)
			if aok && cok {
				return max(0, c-a)
			}
		}
		low, ok := staticIndex(x.Low)
		if x.Low != nil && !ok {
			return 0
		}
		high, ok := staticIndex(x.High)
		if x.High == nil {
			high = e.minLength(b, x.X, budget)
		} else if !ok {
			return 0
		}
		return max(0, high-low)
	case *ssa.Call:
		if builtin(x) == "append" {
			return e.minLength(b, x.Call.Args[0], budget) + e.minLength(b, x.Call.Args[1], budget)
		}
	}
	return 0
}

func indexOperands(x *ssa.IndexAddr, arg func(ssa.Value) string) (i, n string) {
	i = runtimeOperand(x.Index, arg)
	if a := indexedArray(x.X.Type()); a != nil {
		return i, fmt.Sprint(a.Len())
	}
	return i, "len(" + arg(x.X) + ")"
}

// An explicit high bound may reach capacity. An omitted high bound
// still limits the low bound to the current length.
func (e *emitter) safeSlice(b *body, x *ssa.Slice) bool {
	budget := 32
	n := e.minLength(b, x.X, &budget)
	if load, ok := x.X.(*ssa.UnOp); ok && x.High != nil {
		if view := b.views[load.X]; view != nil && view.id < 0 && !view.element && !view.array {
			n = view.limit - view.low
		}
	}
	// All bounds in x[i+a:i+b:i+c] stay in order if their common
	// base is nonnegative and even the largest cannot overflow.
	if lo, ok := x.Low.(*ssa.BinOp); ok && lo.Op == token.ADD && lo.Type() == types.Typ[types.Int] {
		offset := func(v ssa.Value) (int, bool) {
			add, ok := v.(*ssa.BinOp)
			if !ok || add.Op != token.ADD || add.X != lo.X {
				return 0, false
			}
			return staticIndex(add.Y)
		}
		a, aok := offset(lo)
		c, cok := offset(x.High)
		if aok && cok && a <= c {
			if x.Max == nil {
				return b.within(x.High, n+1)
			}
			d, dok := offset(x.Max)
			return dok && c <= d && b.within(x.Max, n+1)
		}
	}
	low, ok := staticIndex(x.Low)
	if x.Low != nil && !ok {
		return false
	}
	if x.Max != nil {
		most, ok := staticIndex(x.Max)
		// For x[lo:hi:k+i], k is a lower bound for k+i when the
		// variable part is nonnegative and cannot overflow.
		if add, sum := x.Max.(*ssa.BinOp); sum && add.Op == token.ADD && add.Type() == types.Typ[types.Int] {
			variable := add.Y
			most, ok = staticIndex(add.X)
			if !ok {
				most, ok = staticIndex(add.Y)
				variable = add.X
			}
			if !ok || most > n || !b.within(variable, n-most+1) {
				return false
			}
		}
		if !ok || most > n {
			return false
		}
		n = most
	}
	if x.High == nil {
		return low <= n
	}
	if low == 0 {
		return b.within(x.High, n+1)
	}
	high, ok := staticIndex(x.High)
	return ok && low <= high && high <= n
}

type sliceBounds struct {
	low, high, most, limit string
	capacity, three        bool
}

func sliceOperands(x *ssa.Slice, arg func(ssa.Value) string) sliceBounds {
	var r sliceBounds
	if a := indexedArray(x.X.Type()); a != nil {
		r.high = fmt.Sprint(a.Len())
		r.limit = r.high
	} else {
		r.high = "len(" + arg(x.X) + ")"
		r.limit = "cap(" + arg(x.X) + ")"
		r.capacity = true
	}
	return r.bind(x, func(v ssa.Value) string { return runtimeOperand(v, arg) })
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

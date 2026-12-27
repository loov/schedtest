package ssac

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

func (e *emitter) planIndex(b *body, x *ssa.IndexAddr) {
	budget := 32
	if b.within(x.Index, e.minLength(b, x.X, &budget)) {
		return
	}
	if b.fn.Recover != nil || len(b.scope) != 0 {
		fail(b.fn, x, "index fault needs deferred cleanup")
	}
	if b.bounds == nil {
		b.bounds = map[*ssa.IndexAddr]bool{}
	}
	b.bounds[x] = true
	e.panics, e.printf = true, true
}

func (e *emitter) guardIndex(b *body, x *ssa.IndexAddr, arg func(ssa.Value) string) {
	if !b.bounds[x] {
		return
	}
	i := runtimeOperand(x.Index, arg)
	var n string
	if a := indexedArray(x.X.Type()); a != nil {
		n = fmt.Sprint(a.Len())
	} else {
		n = "len(" + arg(x.X) + ")"
	}
	prefix := fmt.Sprintf("%s %s: runtime error: index out of range [", site(x.Parent(), x.Pos()), x.Parent().Name())
	e.line("if uint64(%s)>=uint64(%s){", i, n)
	e.line("text:=%q+fmt.Sprint(%s)+\"]\"", prefix, i)
	e.line("if %s>=0{text+=\" with length \"+fmt.Sprint(%s)}", i, n)
	e.line("s.Panic=st.NewStudyPanic(text,\"runtime.boundsError\");*f=frame%sSSA{PC:-1};return}", b.suffix)
}

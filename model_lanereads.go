package schedtest

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// memoryReads lists the variables that an instruction reads, each as a pointer
// to it or as a slice of them. It reports false for an instruction that can
// read others, which holds for every one that is not listed here. A map or a
// channel is no variable, and what changes one counts as acting.
func (b *laneBody) memoryReads(ins ssa.Instruction) ([]ssa.Value, bool) {
	switch x := ins.(type) {
	case *ssa.Alloc, *ssa.BinOp, *ssa.ChangeInterface, *ssa.ChangeType, *ssa.DebugRef, *ssa.Extract, *ssa.Field, *ssa.FieldAddr,
		*ssa.If, *ssa.Index, *ssa.IndexAddr, *ssa.Jump, *ssa.Lookup, *ssa.MakeChan, *ssa.MakeClosure, *ssa.MakeInterface, *ssa.MakeMap,
		*ssa.MakeSlice, *ssa.Phi, *ssa.Slice, *ssa.SliceToArrayPointer, *ssa.Store, *ssa.TypeAssert:
		return nil, true
	case *ssa.UnOp:
		switch x.Op {
		case token.MUL:
			return []ssa.Value{x.X}, true
		case token.NOT, token.SUB, token.XOR:
			return nil, true
		}
	case *ssa.Convert:
		if _, ok := x.X.Type().Underlying().(*types.Slice); ok {
			return b.elementReads(nil, x.X)
		}
		return nil, true
	case *ssa.Call:
		if fn, ok := x.Call.Value.(*ssa.Builtin); ok {
			return nil, slices.Contains([]string{"len", "cap", "min", "max"}, fn.Name())
		}
		if fn, _ := b.callee(&x.Call); !b.pure(intrinsicOf(fn)) {
			return nil, false
		}
		var reads []ssa.Value
		for _, arg := range x.Call.Args {
			var ok bool
			if reads, ok = b.elementReads(reads, arg); !ok {
				return nil, false
			}
		}
		return reads, true
	}
	return nil, false
}

// elementReads appends what a conversion or a call that only computes a value
// reads through an operand, which is the elements of a slice. An interface
// holds a copy that never changes, and no such call follows a pointer in it.
func (b *laneBody) elementReads(reads []ssa.Value, x ssa.Value) ([]ssa.Value, bool) {
	plain := func(t types.Type) bool { return types.IsInterface(t) || len(b.traceLayout(t).cells) == 0 }
	t := x.Type()
	list, ok := t.Underlying().(*types.Slice)
	switch {
	case !ok:
		return reads, plain(t)
	case !plain(list.Elem()):
		return nil, false
	case b.value(x).Null || b.fresh(x):
		return reads, true
	}
	if s, ok := x.(*ssa.Slice); ok {
		if _, array := s.X.Type().Underlying().(*types.Pointer); array {
			x = s.X // the array says more about where it lies
		}
	}
	return append(reads, x), true
}

// fresh reports whether a slice lies in memory that a conversion or a modeled
// call made. A loop cannot change it, since foldsMemory refuses a store there.
func (b *laneBody) fresh(x ssa.Value) bool {
	switch x := x.(type) {
	case *ssa.Convert:
		return isText(x.X.Type())
	case *ssa.Call:
		fn, _ := b.callee(&x.Call)
		return b.pure(intrinsicOf(fn))
	}
	return false
}

// span is n words of memory.
type span struct{ addr, n int64 }

// spans returns the setup memory behind a pointer or a slice, or nil if setup did
// not fix the address.
func (b *laneBody) spans(x ssa.Value) (out []span) {
	if ptr, ok := x.Type().Underlying().(*types.Pointer); ok {
		for _, addr := range b.value(x).Values {
			out = append(out, span{addr, width(ptr.Elem())})
		}
		return out
	}
	base, n := b.elements(x)
	for i := range base {
		out = append(out, span{base[i], n[i] * width(x.Type().Underlying().(*types.Slice).Elem())})
	}
	return out
}

// overlaps reports whether two pointers or slices can lead to the same word.
func (b *laneBody) overlaps(x, y ssa.Value) bool {
	f, g := b.value(x), b.value(y)
	if f.Object != g.Object || f.Object != nil {
		return f.Object == g.Object
	}
	xs, ys := b.spans(x), b.spans(y)
	return xs == nil || ys == nil || slices.ContainsFunc(xs, func(s span) bool {
		return slices.ContainsFunc(ys, func(t span) bool { return s.addr < t.addr+t.n && t.addr < s.addr+s.n })
	})
}

// settled reports whether what an instruction reads does not depend on which
// lanes the loop changed before. foldsMemory looks at the other variables that
// it changes.
func (l *laneLoop) settled(ins ssa.Instruction) bool {
	reads, ok := l.memoryReads(ins)
	if !ok {
		return !l.lanes && len(l.stores) == 0
	}
	return !l.lanes || !slices.ContainsFunc(reads, func(x ssa.Value) bool {
		if l.local(x) != nil || l.memory(x) || l.inLoop(x) || l.value(x).Object != nil {
			return false // what the code allocates is no lane
		}
		at := l.spans(x)
		return l.lane(x) || at == nil || slices.ContainsFunc(at, func(s span) bool {
			return l.names(s.addr, s.n) != 0 && !(l.fixedWords([]int64{s.addr}, s.n) && !l.changes([]int64{s.addr}, s.n))
		})
	})
}

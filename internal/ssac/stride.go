package ssac

import (
	"go/token"
	"go/types"
	"math/bits"

	"golang.org/x/tools/go/ssa"
)

func (e *emitter) arrayLen(id int, a *types.Array) int64 {
	return 1 + ((a.Len() - 1) >> e.arrayShift[id])
}

// Pack widely spaced buckets in the snapshot. Only the physical array
// and its journal use the shifted index. Keep the source type for bounds
// checks and restore the original index when reporting changes.
func (e *emitter) planStrides() {
	if e.sharedMemory || e.lanes != nil || e.edges || len(e.headers) != 0 {
		return
	}
	for v, id := range e.fields {
		a, ok := e.types[id].(*types.Array)
		if !ok || !scalar(a.Elem()) || a.Len() < 64 {
			continue
		}
		cell, ok := v.(*ssa.Alloc)
		if !ok || !closureOnly(cell) {
			continue
		}
		if e.arrayShift == nil {
			e.arrayShift = make(map[int]int)
		}
		e.arrayShift[id] = bits.UintSize
	}
	if len(e.arrayShift) == 0 {
		return
	}
	for _, bodies := range [][]*body{e.groups, e.checks} {
		for _, b := range bodies {
			for v, id := range b.captures {
				if shift := e.arrayShift[id]; shift > 0 {
					n := e.types[id].(*types.Array).Len()
					e.arrayShift[id] = min(shift, b.indexShift(v, int(n)))
				}
			}
		}
	}
	// Require at least one nonzero index to determine the stride.
	for id, shift := range e.arrayShift {
		if shift == bits.UintSize {
			delete(e.arrayShift, id)
		}
	}
}

// Setup may specialize an allocation for each invocation of a helper.
// Its original uses must rule out initializers and indirect captures.
func closureOnly(cell *ssa.Alloc) bool {
	for _, use := range *cell.Referrers() {
		switch use.(type) {
		case *ssa.DebugRef, *ssa.MakeClosure:
		default:
			return false
		}
	}
	return true
}

// Every direct index must be in bounds and a multiple of the stride.
// Zero imposes no constraint. An address in the reference layout can
// also be reached by an unscaled offset, so leave that array intact.
func (b *body) indexShift(v ssa.Value, n int) int {
	if _, ok := v.(*ssa.FreeVar); !ok {
		return 0
	}
	if _, ok := b.layout.refs[v]; ok {
		return 0
	}
	shift := bits.UintSize
	for _, use := range *v.Referrers() {
		if _, ok := use.(*ssa.DebugRef); ok {
			continue
		}
		x, ok := use.(*ssa.IndexAddr)
		if !ok || x.X != v || !b.within(x.Index, n) || !directElement(x) {
			return 0
		}
		index := x.Index
		if mul, ok := index.(*ssa.BinOp); ok && mul.Op == token.MUL {
			index = mul.Y
		}
		k, ok := staticIndex(index)
		if !ok {
			return 0
		}
		shift = min(shift, bits.TrailingZeros(uint(k)))
	}
	return shift
}

// A pointer passed to a helper or captured by another closure may
// survive a pause or participate in an address comparison.
func directElement(x *ssa.IndexAddr) bool {
	for _, use := range *x.Referrers() {
		switch op := use.(type) {
		case *ssa.DebugRef:
		case *ssa.Store:
			if op.Addr != x {
				return false
			}
		case *ssa.UnOp:
			if op.Op != token.MUL || op.X != x {
				return false
			}
		default:
			return false
		}
	}
	return true
}

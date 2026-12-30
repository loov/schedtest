package compiler

import (
	"go/types"
)

const maxSharedFields = 1024

// Each statically addressed row has its own field bindings. A row
// must occupy at least one slot so the same limit bounds nested arrays.
func recordArray(a *types.Array) bool {
	_, ok := a.Elem().Underlying().(*types.Struct)
	return ok && a.Len() > 0 && a.Len() <= maxSharedFields
}

// Charge the array limit across all dimensions before allocating any
// row slots. Each innermost array keeps its ordinary scalar backing.
func scalarArray(a *types.Array) bool {
	limit := int64(1 << 16)
	for {
		if a.Len() == 0 || a.Len() > limit {
			return false
		}
		if scalar(a.Elem()) {
			return true
		}
		limit /= a.Len()
		row, ok := a.Elem().(*types.Array)
		if !ok {
			return false
		}
		a = row
	}
}

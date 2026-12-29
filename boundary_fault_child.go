//go:build schedtest_ssa

package schedtest

// MakeSlicePanic uses the same element size and limits as a managed
// allocation. Generated code calls it only on the fault edge.
func MakeSlicePanic(site string, n, capacity, size int64) ModelPanic {
	return NewModelPanic(site+string(makeSliceFault(n, capacity, size)), "runtime.errorString")
}

// SliceBound keeps an unsigned index with its high bit set distinct from
// a negative signed index of the same width.
func SliceBound(x int64, unsigned bool) indexBound {
	return indexBound{x, unsigned}
}

// SlicePanic reports the first invalid bound from right to left, using
// the same wording and bound priority as a managed slice.
func SlicePanic(site string, low, high, most indexBound, limit int64, capacity, three bool) ModelPanic {
	err := sliceError(low, high, most, limit, capacity, three)
	return NewModelPanic(site+err.text, "runtime.boundsError")
}

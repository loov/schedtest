//go:build schedtest_ssa

package schedtest

// MakeSlicePanic uses the same element size and limits as a managed
// allocation. Generated code calls it only on the fault edge.
func MakeSlicePanic(site string, n, capacity, size int64) ModelPanic {
	return NewModelPanic(site+string(makeSliceFault(n, capacity, size)), "runtime.errorString")
}

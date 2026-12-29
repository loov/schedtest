//go:build schedtest_compiledonly || schedtest_ssa

package schedtest

// A compiled child never needs interpreter dispatch. The host can opt
// into the same restriction to find tests missing their RunTest boundary.
const compiledOnly = true

func (*Executor) runFrames(int) (bool, int) {
	panic(limitation("schedtest: compiled execution requires a bound SSA graph"))
}

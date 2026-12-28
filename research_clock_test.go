package schedtest

import "testing"

func TestFixedClockSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := studyPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Sleepers"), 67, 86, 27, 32)
	checkFixedGraph(t, dir, pkg.Func("Saturate"), 6, 6, 1, 1)
	// Two sleeps started at different times can have the same deadline.
	// Only the interpreter retains their original durations until wake.
	checkFixedGraphMerges(t, dir, pkg.Func("Variable"), 64, 104, 44, 124, 6)
	checkSharedGraphMerges(t, dir, pkg.Func("Variable"), 166, 288, 129, 3506, 10)
	guardBoundary(t, map[string]string{})
	studyGoTest(t, dir, "TestClock", "TestClockHistory")
}

func TestStudyClockValues(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := studyPackage(t, dir)
	t.Run("elapsed", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Elapsed"), 28, 36, 12, 14) })
	t.Run("extremes", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Extremes"), 2, 2, 1, 1) })
	guardBoundary(t, map[string]string{})
	studyGoTest(t, dir, "TestArithmetic")
}

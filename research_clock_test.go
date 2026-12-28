package schedtest

import "testing"

func TestFixedClockSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/clock"
	pkg := studyPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Sleepers"), 67, 86, 27, 32)
	checkFixedGraph(t, dir, pkg.Func("Saturate"), 6, 6, 1, 1)
	guardBoundary(t, map[string]string{})
	studyGoTest(t, dir, "TestClock", "TestClockHistory")
}

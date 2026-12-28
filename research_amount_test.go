package schedtest

import "testing"

func TestFixedNamedInteger(t *testing.T) {
	const dir = "internal/ssac/testdata/amount"
	checkFixedGraph(t, dir, studyPackage(t, dir).Func("Credits"), 2, 2, 1, 1)
}

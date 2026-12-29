package schedtest

import "testing"

func TestFixedRowCopy(t *testing.T) {
	const dir = "internal/ssac/testdata/rowcopy"
	checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Copy"), 4, 5, 2, 2)
}

package schedtest

import (
	"strings"
	"testing"
)

func TestFixedNamedInteger(t *testing.T) {
	const dir = "internal/ssac/testdata/amount"
	pkg := studyPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Credits"), 2, 2, 1, 1)
	checkFixedGraph(t, dir, pkg.Func("Select"), 11, 16, 7, 8)
	for _, name := range []string{"NonScalar", "CompareRows"} {
		if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
			t.Fatal(name, err)
		}
	}
}

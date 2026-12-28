package schedtest

import (
	"strings"
	"testing"
)

func TestFixedMaps(t *testing.T) {
	const dir = "internal/ssac/testdata/maps"
	pkg := studyPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Forward", 3, 3, 1, 1},
		{"Parameter", 1, 1, 1, 1},
		{"Borrow", 5, 5, 2, 2},
		{"Missing", 1, 1, 1, 1},
		{"LocalRange", 8, 12, 5, 6},
		{"LocalDead", 3, 4, 2, 2},
		{"Range", 5, 5, 3, 3},
		{"Alias", 6, 7, 2, 2},
		{"Merge", 8, 12, 6, 6},
		{"Group", 26, 54, 29, 90},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	for _, name := range []string{"Rebound", "Unsupported", "NilWrite", "CheckWrite", "Repeated", "MapEscape", "ChangedOperand", "PausedOperand"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "maps.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedExercise(t *testing.T) {
	const dir = "internal/ssac/testdata/dynamic"
	pkg := studyPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("exercise"), 7, 7, 2, 2)
	guardBoundary(t, map[string]string{})
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestCompiledExercise$", ".")
}

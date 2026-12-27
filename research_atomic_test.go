package schedtest

import (
	"strings"
	"testing"
)

func TestFixedAtomicSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/atomics"
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestShared$", ".") })
	pkg := studyPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Compete", 31, 48, 19, 58},
		{"Words", 14, 14, 1, 1},
		{"Argument", 7, 8, 3, 3},
		{"Repeated", 7, 7, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	for _, name := range []string{"Pointer", "Box", "Address", "WriteCheck", "Unknown"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedAtomicMutationSSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := studyPackage(t, dir)
	code, err := boundaryCode(pkg.Func("publish"))
	if err != nil {
		t.Fatal(err)
	}
	compareFixedStudy(t, dir, "publication", code)
}

package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedLaneObserverSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/laneobserver"
	pkg := studyPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestShared(Three)?$", ".") })
	t.Run("RunTest", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestCaseObserver$", ".") })
	for _, name := range []string{"Write", "CallbackWrite", "Escape", "Dynamic", "Rebind", "Alias", "Inferred", "Outside", "MutatingRange", "SkipRange", "ShiftedRange"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") && !strings.Contains(err.Error(), "sum.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}

	body, err := os.ReadFile("internal/ssac/testdata/fixed/lanes.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lanes.go")
	studyWrite(t, path, append([]byte("package "+pkg.Pkg.Name()+"\n"), body...))
	for _, tc := range []struct {
		name                                       string
		states, steps, runs, paths, reduced, edges int
	}{
		{"Direct", 13, 25, 13, 16, 13, 25},
		{"Callback", 13, 25, 13, 16, 13, 25},
		{"Sum", 15, 31, 17, 20, 11, 20},
		{"SumThree", 35, 94, 60, 120, 17, 36},
		{"RangeSum", 35, 94, 60, 120, 17, 36},
		{"ReverseSum", 15, 31, 17, 20, 11, 20},
		{"MixedSum", 16, 36, 21, 24, 16, 36},
		{"RepeatedSum", 13, 27, 15, 20, 13, 27},
		{"PausedSum", 21, 42, 22, 35, 21, 42},
		{"ExtraSum", 16, 36, 21, 24, 16, 36},
		{"ReusedLoad", 16, 36, 21, 24, 16, 36},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.paths)
			code := fmt.Appendf(fixedWithModel(t, fn), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=%d,%d,%d,%d\nconst dropLiteralSSA=false\n", tc.states, tc.steps, tc.reduced, tc.edges)
			runFixedStudy(t, dir, path, code, true)
		})
	}
}

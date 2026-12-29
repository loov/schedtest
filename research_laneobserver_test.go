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
	pkg := loadTestPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestShared(Graph)?$", ".")
	})
	t.Run("RunTest", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestCaseObserver$", ".")
	})
	for _, name := range []string{"Write", "CallbackWrite", "Escape", "Dynamic", "Rebind", "Alias", "Inferred", "Outside", "MutatingRange", "ShiftedRange"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") && !strings.Contains(err.Error(), "sum.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}

	body, err := os.ReadFile("internal/ssac/testdata/fixed/lanes.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lanes.go")
	writeTestFile(t, path, append([]byte("package "+pkg.Pkg.Name()+"\n"), body...))
	for _, tc := range []struct {
		name                                             string
		states, steps, runs, paths, reduced, edges, swap int
	}{
		{"Direct", 13, 25, 13, 16, 13, 25, 0},
		{"Callback", 13, 25, 13, 16, 13, 25, 1},
		{"Sum", 15, 31, 17, 20, 11, 20, -1},
		{"SumThree", 35, 94, 60, 120, 17, 36, -1},
		{"RangeSum", 35, 94, 60, 120, 17, 36, -1},
		{"RepeatedRange", 23, 50, 28, 66, 17, 33, -1},
		{"ReverseSum", 15, 31, 17, 20, 11, 20, -1},
		{"MixedSum", 16, 36, 21, 24, 16, 36, 0},
		{"RepeatedSum", 13, 27, 15, 20, 13, 27, 1},
		{"PausedSum", 21, 42, 22, 35, 21, 42, 0},
		{"ExtraSum", 16, 36, 21, 24, 16, 36, 1},
		{"ReusedLoad", 16, 36, 21, 24, 16, 36, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.paths)
			code := fmt.Appendf(fixedWithModel(t, fn), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=%d,%d,%d,%d\nconst dropLiteralSSA=false\n", tc.states, tc.steps, tc.reduced, tc.edges)
			code = fmt.Appendf(code, "func init(){rejectedSwapSSA=%d}\n", tc.swap)
			runFixedStudy(t, dir, path, code, true)
		})
	}
}

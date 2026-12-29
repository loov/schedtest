package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedLaneOrderedSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/laneobserver"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"ChangedStride", "PastEnd", "PauseInsideScan", "SavedAddress", "WriteThroughAlias"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "ordered.go:") && !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	body, err := os.ReadFile("internal/ssac/testdata/fixed/lanes.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lanes.go")
	writeTestFile(t, path, append([]byte("package laneobserver\n"), body...))
	for _, tc := range []struct {
		name                                             string
		states, steps, runs, paths, reduced, edges, swap int
	}{
		{"OrderedRead", 69, 203, 135, 330, 69, 203, 1},
		{"ContinuePaths", 27, 68, 42, 100, 27, 68, 0},
		{"FirstIndex", 13, 25, 13, 14, 13, 25, 1},
		{"SkipRange", 13, 25, 13, 16, 13, 25, 1},
		// Counting records depends on order in general. With only
		// zeros and ones here, swapping the workers still passes.
		{"CountRecords", 14, 28, 15, 18, 14, 28, -1},
		{"ByTwo", 15, 36, 22, 28, 11, 24, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.paths)
			code := fmt.Appendf(fixedWithModel(t, fn), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=%d,%d,%d,%d\nconst dropLiteralSSA=false\n", tc.states, tc.steps, tc.reduced, tc.edges)
			code = fmt.Appendf(code, "func init(){rejectedSwapSSA=%d}\n", tc.swap)
			runFixedStudy(t, dir, path, code, true)
		})
	}
	t.Run("RunTest", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestCaseOrderedRead$", ".")
	})

	const model = "internal/modeltest"
	kept := loadTestPackage(t, model).Func("TestLaneKept").AnonFuncs
	replay, err := os.ReadFile("internal/ssac/testdata/fixed/lanereplay.txt")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "replay.go")
	writeTestFile(t, target, append([]byte("package modeltest\n"), replay...))
	// The first worker chooses one, then the second finishes
	// with zero. The first writes after the scan but before the
	// reader checks the result. Moving the write before the scan
	// must prevent the panic.
	for i, name := range map[int]string{
		15: "Half", 16: "SkippedSlot", 21: "DigitsGlobal", 22: "PositionFlag",
		24: "CountAtPosition", 26: "Bits", 27: "Digits", 28: "Even",
		30: "Position", 31: "CountUntil",
	} {
		t.Run(name, func(t *testing.T) {
			code := append(fixedWithModel(t, kept[i]), "var schedulesSSA=[]string{\"0,0.1,1,1,1,2,2,0,2\"}\n"...)
			code = append(code, "func init(){passingSSA = []string{\"0,0.1,1,1,1,0,2,2,2\"}}\n"...)
			runFixedStudy(t, model, target, code, true, kept[i])
		})
	}
}

package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedLaneRangeSSA(t *testing.T) {
	const model = "internal/modeltest"
	kept := loadTestPackage(t, model).Func("TestLaneKept").AnonFuncs
	body, err := os.ReadFile("internal/ssac/testdata/fixed/lanes.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lanes.go")
	writeTestFile(t, path, append([]byte("package modeltest\n"), body...))
	for _, tc := range []struct {
		name                             string
		i, states, steps, reduced, edges int
	}{
		{"Count", 33, 155, 370, 90, 195},
		{"Any", 34, 154, 369, 89, 194},
		{"Largest", 35, 154, 369, 89, 194},
		{"LargestGlobal", 36, 165, 379, 95, 199},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fmt.Appendf(fixedWithModel(t, kept[tc.i]), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=%d,%d,%d,%d\nconst dropLiteralSSA=false\n", tc.states, tc.steps, tc.reduced, tc.edges)
			runFixedStudy(t, model, path, code, true, kept[tc.i])
		})
	}

	const dir = "internal/ssac/testdata/laneobserver"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"RangeBudget", "ScanBudget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), ".go:") || !strings.Contains(err.Error(), "instruction budget") {
				t.Fatalf("missing budget diagnostic: %v", err)
			}
		})
	}
	t.Run("MultipleContinues", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg.Func("MultipleContinues")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("CountZero", func(t *testing.T) {
		fn := pkg.Func("CountZero")
		checkFixedGraph(t, dir, fn, 15, 37, 23, 28)
		path := filepath.Join(t.TempDir(), "lanes.go")
		writeTestFile(t, path, append([]byte("package laneobserver\n"), body...))
		code := append(fixedWithModel(t, fn), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=15,37,11,24\nconst dropLiteralSSA=false\n"...)
		runFixedStudy(t, dir, path, code, true)
	})
	t.Run("RunTest", func(t *testing.T) { runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestCaseRange$", ".") })
	for _, name := range []string{"VariableShift", "VariableDivisor", "CrossColumn", "LockInScan", "OtherGlobal"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), ".go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

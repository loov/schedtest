package schedtest

import (
	"strings"
	"testing"
)

func TestFixedLaneRange(t *testing.T) {
	const model = "internal/modeltest"
	modelPkg := fixturePackage(model)
	for _, tc := range []struct {
		name                          string
		row                           string
		states, steps, reduced, edges int
	}{
		{"Count", "count", 155, 370, 90, 195},
		{"Any", "any", 154, 369, 89, 194},
		{"Largest", "largest", 154, 369, 89, 194},
		{"LargestGlobal", "largest in memory", 165, 379, 95, 199},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, modelPkg(t).Func("TestLaneKept"), tc.row)
			checkFixedLanePartitions(t, model, fn, tc.states, tc.steps, tc.reduced, tc.edges)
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
		checkFixedLanePartitions(t, dir, fn, 15, 37, 11, 24)
	})
	t.Run("Run", func(t *testing.T) { runGoTests(t, dir, "TestCaseRange") })
	for _, name := range []string{"VariableShift", "VariableDivisor", "CrossColumn", "LockInScan", "OtherGlobal"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), ".go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

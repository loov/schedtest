package schedtest

import (
	"strings"
	"testing"
)

func TestFixedLaneOrdered(t *testing.T) {
	const dir = "internal/ssac/testdata/laneobserver"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"ChangedStride", "PastEnd", "PauseInsideScan", "SavedAddress", "WriteThroughAlias"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "ordered.go:") && !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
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
			checkLaneGraph(t, dir, fn, tc.states, tc.steps, tc.reduced, tc.edges, tc.swap, false, true)
		})
	}
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, dir, "TestCaseOrderedRead")
	})

	const model = "internal/modeltest"
	modelPkg := fixturePackage(model)
	// The first worker chooses one, then the second finishes
	// with zero. The first writes after the scan but before the
	// reader checks the result. Moving the write before the scan
	// must prevent the panic.
	for row, name := range map[string]string{"half": "Half", "skipped slot": "SkippedSlot", "digits in memory": "DigitsGlobal", "flag of a position": "PositionFlag", "count at a position": "CountAtPosition", "bits": "Bits", "digits": "Digits", "even": "Even", "position": "Position", "count until": "CountUntil"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, modelPkg(t).Func("TestLaneKept"), row)
			checkLaneReplay(t, model, fn, []string{"0,0.1,1,1,1,0,2,2,2"}, "0,0.1,1,1,1,2,2,0,2")
		})
	}
}

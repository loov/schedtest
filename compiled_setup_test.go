package schedtest

import (
	"bytes"
	"strings"
	"testing"
)

func TestFixedSetupSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/setupcase"
	pkg := loadTestPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestSetupShared$", ".") })
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Bindings", 15, 32, 18, 24},
		{"Branches", 35, 66, 33, 90},
		{"Views", 3, 4, 2, 2},
		{"DistinctViews", 3, 4, 2, 2},
		{"DistinctRecords", 3, 4, 2, 2},
		{"Channels", 24, 40, 17, 70},
		{"Rotate", 1, 1, 1, 1},
		{"Width", 1, 1, 1, 1},
		{"Nested", 1, 1, 1, 1},
		{"ZeroGlobal", 1, 1, 1, 1},
		{"TrueGlobal", 3, 4, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			// Each specialization shares the source program with subsequent
			// model analysis and emission, even for repeated closure creation.
			before, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			after, err := compileFixedSetup(fn)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("unstable setup emission: %v", err)
			}
		})
	}
	for _, name := range []string{"Endless", "OverBudget", "Large", "BadGroup", "Divide", "Bounds", "Taken", "Unknown"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("ConcurrentExplore", func(t *testing.T) {
		const dir = "internal/modeltest"
		checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("TestConcurrentExplore").AnonFuncs[0], 255, 486, 237, 34650)
	})
}

func TestFixedSetupReplaySSA(t *testing.T) {
	const dir = "internal/modeltest"
	fn := loadTestPackage(t, dir).Func("TestLoopFieldChanges").AnonFuncs[0]
	compareFixedStudy(t, dir, "setupreplay", fixedWithModel(t, fn), fn)
}

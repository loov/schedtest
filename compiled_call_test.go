package schedtest

import (
	"strings"
	"testing"
)

func TestFixedCalls(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Multi", 20, 23, 4, 4},
		{"Ignored", 19, 25, 7, 8},
		{"BranchCalls", 101, 164, 67, 428},
		{"BranchLoop", 10, 13, 4, 4},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	t.Run("NestedBranches", func(t *testing.T) {
		// pick no longer needs its input at the commit step. At the
		// second iteration, 1+2 and 3+0 have the same continuation.
		checkFixedGraphMerges(t, dir, pkg.Func("NestedBranches"), 34, 46, 13, 16, 4)
	})
	for _, name := range []string{"UnboundedCall", "LargeCall", "ConditionalDefer"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "calls.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedModelCalls(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	t.Run("ClosureRelocation", func(t *testing.T) {
		checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func("TestClosureRelocation"), ""), 3, 3, 1, 1)
	})
	t.Run("IntegralConstants", func(t *testing.T) {
		checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func("TestIntegralConstants"), ""), 1, 1, 1, 1)
	})
	for _, tc := range []struct {
		name string
		row  string
	}{
		{"TestContractSharedMemory", ""},
		{"TestLockStateReductions", "locked"},
		{"TestSnapshotHistory", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg.Func(tc.name), tc.row)
			if _, err := compileFixedSetup(fn); err == nil || !strings.Contains(err.Error(), "unsupported modeled helper") {
				t.Fatalf("missing modeled call diagnostic: %v", err)
			}
		})
	}
}

func TestFixedRecursive(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	t.Run("Recursion", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Recursion"), 61, 75, 15, 15) })
	t.Run("Trees", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Trees"), 5, 5, 1, 1) })
	for _, name := range []string{"BadDepth", "TooDeep", "Mutual", "Increasing"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "recursive.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedResultDefer(t *testing.T) {
	const dir = "internal/ssac/testdata/dynamic"
	pkg := loadTestPackage(t, dir)
	t.Run("recursiveFrames", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("recursiveFrames"), 10, 13, 4, 4) })
	t.Run("returnOrder", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("returnOrder"), 4, 5, 2, 2) })
	t.Run("handoffFrames", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("handoffFrames"), 14, 23, 10, 18) })
	t.Run("closedFrames", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("closedFrames"), 4, 5, 2, 2) })
	t.Run("pausingDefer", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("pausingDefer"), 2, 2, 1, 1) })
	for _, name := range []string{"externalDefer", "conditionalDefer", "dynamicChannel"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "frames_test.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedClosures(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	t.Run("Closures", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Closures"), 8, 9, 2, 2) })
	t.Run("CounterPair", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("CounterPair"), 10, 11, 2, 2) })
	t.Run("CapturedCell", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("CapturedCell"), 4, 5, 2, 2) })
	t.Run("SwitchClosure", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("SwitchClosure"), 8, 9, 2, 2) })
	t.Run("ActorCapture", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("ActorCapture"), 8, 9, 2, 2) })
	for _, name := range []string{"SharedClosure", "nilClosureResult", "closureInLoop", "replaceActor", "writeActor", "leakActor"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "closures.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedRecordResults(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Records", 11, 14, 4, 4},
		{"RecordClosure", 4, 5, 2, 2},
		{"RecordLoop", 3, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	for _, name := range []string{"BranchWrite", "EscapeField", "RecordPointer", "RecordAlias"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "returns.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

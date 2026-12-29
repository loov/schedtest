package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedAtomic(t *testing.T) {
	const dir = atomicDir
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	pkg := fixturePackage(dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"ConditionalDefer", 6, 6, 2, 2},
		{"ConditionalStores", 71, 132, 62, 344},
		{"Deferred", 28, 42, 15, 44},
		{"Compete", 31, 48, 19, 58},
		{"Words", 14, 14, 1, 1},
		{"Argument", 7, 8, 3, 3},
		{"Repeated", 7, 7, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	t.Run("ConditionalPhi", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg(t).Func("ConditionalPhi")); err == nil || !strings.Contains(err.Error(), "conditional.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Panic", func(t *testing.T) {
		code, err := compileFixedSetup(pkg(t).Func("Panic"))
		if err != nil {
			t.Fatal(err)
		}
		compareFixedFixture(t, dir, "_checks/atomic_panic.go", code, pkg(t).Func("Panic"))
	})
	for _, name := range []string{"LoopDefer", "Pointer", "Box", "Address", "WriteCheck", "Unknown"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedAtomicModel(t *testing.T) {
	pkg := fixturePackage(modelDir)
	t.Run("TestAtomic", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestAtomic"), ""), 28, 44, 17, 45)
	})
	t.Run("OperandOrder", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestOperandOrderActors"), "atomic"), 12, 18, 7, 10)
	})
	t.Run("FusedSend", func(t *testing.T) {
		checkFixedGraph(t, modelDir, pkg(t).Func("fusedSend"), 17, 25, 9, 18)
	})
	t.Run("Projection", func(t *testing.T) {
		fn := fixtureSetup(t, pkg(t).Func("TestNativeProjection"), "")
		code := fixedWithModel(t, fn)
		compareFixedFixture(t, modelDir, "_checks/atomic_projection.go", code, fn)
	})
}

func TestFixedMutation(t *testing.T) {
	pkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name     string
		deadlock bool
	}{
		{"publish", false},
		{"reuse", false},
		{"increment", false},
		{"readCursor", false},
		{"notification", true},
	} {
		name := tc.name
		t.Run(name, func(t *testing.T) {
			fn := pkg(t).Func(name)
			code, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar mutationSSA = %s\nconst deadlockSSA = %t\n", name, tc.deadlock)
			compareFixedFixture(t, modelDir, "_checks/publication.go", code, fn)
		})
	}
}

const atomicDir = "internal/ssac/testdata/atomics"

func TestFixedAtomicPlan(t *testing.T) {
	pkg := loadTestPackage(t, atomicDir)
	code, err := compileFixedSetup(pkg.Func("Compete"))
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, atomicDir, "_checks/atomic_plan.go", code)
}

func TestCompiledOnce(t *testing.T) {
	pkg := fixturePackage(caseDir)
	for _, name := range []string{"OnceStep", "OnceAtomic"} {
		t.Run(name, func(t *testing.T) { checkFixedGraph(t, caseDir, pkg(t).Func(name), 19, 30, 12, 26) })
	}
	for _, name := range []string{"oncePanic", "onceFault", "onceNil", "onceDefer", "onceNested", "onceRebind"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "once.go:") {
				t.Fatalf("missing source diagnostic for %s: %v", name, err)
			}
		})
	}
}

func TestFixedWaitGroup(t *testing.T) {
	const dir = "internal/ssac/testdata/waitgroup"
	pkg := fixturePackage(dir)
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Retry", 37, 72, 36, 164},
		{"Join", 20, 40, 21, 60},
		{"Order", 7, 9, 3, 3},
		{"Zero", 3, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	t.Run("Blocked", func(t *testing.T) {
		compareFixedFixture(t, dir, "_checks/waitgroup.go", fixedWithModel(t, pkg(t).Func("Blocked")), pkg(t).Func("Blocked"))
	})
	t.Run("BlockedGroups", func(t *testing.T) {
		compareFixedFixture(t, dir, "_checks/blocked_groups.go", fixedWithModel(t, pkg(t).Func("BlockedGroups")), pkg(t).Func("BlockedGroups"))
	})
	for _, name := range []string{"LoopDefer", "NoProgress", "Spin", "Extra", "Duplicate", "Underflow", "Overflow", "Add", "Indirect", "Repeated", "DeferredWait"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedWaitGroupModel(t *testing.T) {
	pkg := fixturePackage(modelDir)
	t.Run("Dependencies", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestDependencies"), "wait"), 4, 5, 2, 2)
	})
	t.Run("LostUpdate", func(t *testing.T) { checkFixedGraph(t, modelDir, pkg(t).Func("lostUpdate"), 8, 13, 6, 6) })

	// These setups block with the default model. The original replacement
	// tests supply a different implementation of Done that subtracts two.
	for _, tc := range []struct {
		name, test string
		row        string
		remaining  int
	}{
		{"Direct", "TestReplacedOperation", "call", 1},
		{"Deferred", "TestReplacedOperation", "defer", 1},
		{"WaitReason", "TestWaitReason", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg(t).Func(tc.test), tc.row)
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst remainingSSA = %d\n", tc.remaining)
			compareFixedFixture(t, modelDir, "_checks/wait_counts.go", code, fn)
		})
	}
}

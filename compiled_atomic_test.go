package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedAtomic(t *testing.T) {
	const dir = atomicDir
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	pkg := loadTestPackage(t, dir)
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
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	t.Run("ConditionalPhi", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg.Func("ConditionalPhi")); err == nil || !strings.Contains(err.Error(), "conditional.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Panic", func(t *testing.T) {
		code, err := compileFixedSetup(pkg.Func("Panic"))
		if err != nil {
			t.Fatal(err)
		}
		compareFixedFixture(t, dir, "_checks/atomic_panic.go", code, pkg.Func("Panic"))
	})
	for _, name := range []string{"LoopDefer", "Pointer", "Box", "Address", "WriteCheck", "Unknown"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedAtomicModel(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	t.Run("TestAtomic", func(t *testing.T) {
		checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func("TestAtomic"), ""), 28, 44, 17, 45)
	})
	t.Run("OperandOrder", func(t *testing.T) {
		checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func("TestOperandOrderActors"), "atomic"), 12, 18, 7, 10)
	})
	t.Run("FusedSend", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("fusedSend"), 17, 25, 9, 18)
	})
	t.Run("Projection", func(t *testing.T) {
		fn := fixtureSetup(t, pkg.Func("TestNativeProjection"), "")
		code := fixedWithModel(t, fn)
		compareFixedFixture(t, dir, "_checks/atomic_projection.go", code, fn)
	})
}

func TestFixedMutation(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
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
			fn := pkg.Func(name)
			code, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar mutationSSA = %s\nconst deadlockSSA = %t\n", name, tc.deadlock)
			compareFixedFixture(t, dir, "_checks/publication.go", code, fn)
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

package schedtest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
)

//go:embed internal/modeltest/_checks/atomic_projection.go
var probeAtomicProjection []byte

//go:embed internal/modeltest/_checks/publication.go
var probePublication []byte

//go:embed internal/modeltest/_checks/wait_counts.go
var probeWaitCounts []byte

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
		compareFixedFixture(t, modelDir, probeAtomicProjection, code, fn)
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
			compareFixedFixture(t, modelDir, probePublication, code, fn)
		})
	}
}

const atomicDir = "internal/compilertest/atomics"

func TestCompiledOnce(t *testing.T) {
	pkg := fixturePackage(caseDir)
	for _, name := range []string{"oncePanic", "onceFault", "onceNil", "onceDefer", "onceNested", "onceRebind"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "once.go:") {
				t.Fatalf("missing source diagnostic for %s: %v", name, err)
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
			compareFixedFixture(t, modelDir, probeWaitCounts, code, fn)
		})
	}
}

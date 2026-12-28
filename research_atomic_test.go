package schedtest

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedAtomicSSA(t *testing.T) {
	const dir = atomicDir
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestShared$", ".") })
	pkg := studyPackage(t, dir)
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
		if _, err := studyFixed(pkg.Func("ConditionalPhi")); err == nil || !strings.Contains(err.Error(), "conditional.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Panic", func(t *testing.T) {
		code, err := boundaryCode(pkg.Func("Panic"))
		if err != nil {
			t.Fatal(err)
		}
		compareFixedStudy(t, dir, "atomicpanic", code)
	})
	for _, name := range []string{"LoopDefer", "Pointer", "Box", "Address", "WriteCheck", "Unknown"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedAtomicModelSSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := studyPackage(t, dir)
	t.Run("TestAtomic", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("TestAtomic").AnonFuncs[0], 28, 44, 17, 45)
	})
	t.Run("OperandOrder", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("TestOperandOrderActors").AnonFuncs[3], 12, 18, 7, 10)
	})
	t.Run("FusedSend", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("fusedSend"), 17, 25, 9, 18)
	})
	t.Run("Projection", func(t *testing.T) {
		code := fixedWithModel(t, pkg.Func("TestNativeProjection").AnonFuncs[0])
		compareFixedStudy(t, dir, "atomicprojection", code)
	})
}

func TestFixedMutationSSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := studyPackage(t, dir)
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
			code, err := boundaryCode(pkg.Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar mutationSSA = %s\nconst deadlockSSA = %t\n", name, tc.deadlock)
			compareFixedStudy(t, dir, "publication", code)
		})
	}
}

const atomicDir = "internal/ssac/testdata/atomics"
const contestSetup = `m.Initial.World.total.Value=10
m.Check=func(s contestPlanState) error {
	if s.World.flag.Value && s.World.total.Value < 11 {return st.Violation("flag before count")}
	return nil
}`

func TestFixedAtomicPlanSSA(t *testing.T) {
	pkg := studyPackage(t, atomicDir)
	code, err := studyFixed(pkg.Func("Compete"))
	if err != nil {
		t.Fatal(err)
	}
	code = fmt.Appendf(code, "\nfunc planSSA()st.Machine[contestPlanState]{m:=newContestPlan().Machine;%s;return m}\n", contestSetup)
	over := studyPlanOverlay(t, atomicDir)
	dest, err := filepath.Abs(atomicDir + "/compare_ssa_test.go")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := filepath.Abs("internal/ssac/testdata/fixed/atomicplan.txt")
	if err != nil {
		t.Fatal(err)
	}
	over[dest] = fixture
	bin := studyBuild(t, atomicDir, code, over)
	studyRun(t, atomicDir, bin, "-test.run=^TestPlanGraph$")
}

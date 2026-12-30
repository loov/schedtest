package schedtest

import (
	_ "embed"
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

//go:embed internal/compilertest/structcase/_checks/frame_boundary.go
var probeFrameBoundary []byte

// Select the concrete instantiation called by the actor. Forcing a
// helper that isn't there must fail instead of testing inline code twice.
func frameCode(t *testing.T, fn, target *ssa.Function) []byte {
	t.Helper()
	if target == nil {
		t.Fatal("missing frame target")
	}
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	src, err := emitFixedCalls(fn, &a, target)
	if err != nil {
		t.Fatal(err)
	}
	return appendModelFactory(fn, src)
}

// Build the selected machines together. A direct machine test alone
// cannot catch lost frame selection or a collision during registration.
func TestCompiledFrameBoundary(t *testing.T) {
	b := gosource.Build{Context: t.Context()}
	meta, err := b.List(structDir)
	if err != nil {
		t.Fatal(err)
	}
	pkg := loadTestPackage(t, structDir)
	frames := map[*ssa.Function]*ssa.Function{
		pkg.Func("DeferredBounds"):  pkg.Func("deferredBounds"),
		pkg.Func("DeferredDivide"):  pkg.Func("divideResult"),
		pkg.Func("RecoveredResult"): pkg.Func("recoverResult"),
		pkg.Func("RecoverBool"):     pkg.Func("reportFault"),
		pkg.Func("RecoveryWrites"):  pkg.Func("assignFault"),
		pkg.Func("DeferredPair"):    pkg.Func("deferredPair"),
		pkg.Func("DeferredElement"): pkg.Func("deferredElement"),
		pkg.Func("DeferredReceive"): pkg.Func("receiveResult"),
		pkg.Func("DeepSum"):         pkg.Func("sumDepth"),
		pkg.Func("DeepTree"):        pkg.Func("twiceRec"),
		pkg.Func("StackTreeRoots"):  pkg.Func("treeEnds"),
		pkg.Func("DeepTreeRoots"):   pkg.Func("treeEnds"),
		pkg.Func("SilentRoot"):      pkg.Func("silentRoot"),
		pkg.Func("MixedExitDepths"): pkg.Func("mixedExit"),
		pkg.Func("PointerResults"):  pkg.Func("crossDepth"),
	}
	for fn, helper := range frames {
		if fn == nil || helper == nil {
			t.Fatal("missing recursive setup or frame target")
		}
	}
	tmp := t.TempDir()
	files := map[string]string{}
	emit := func(fn *ssa.Function, a *analysis) (compiler.Source, error) {
		frame := frames[fn]
		if frame == nil || a.sharedMemory {
			return emitFixedTemplate(fn, a)
		}
		src, err := emitFixedFrame(fn, a, frame)
		if err != nil {
			t.Fatalf("%s: %v", fn, err)
		}
		delete(frames, fn)
		return src, nil
	}
	if err := writePackageMachines(pkg, meta, tmp, files, emit, setupRoots(pkg)); err != nil {
		t.Fatal(err)
	}
	for fn := range frames {
		t.Errorf("missing frame for %s", fn)
	}
	fixture := filepath.Join(t.TempDir(), "probe.go")
	writeTestFile(t, fixture, probeFrameBoundary)
	files[filepath.Join(meta.Dir, "frame_boundary_test.go")] = fixture
	bin, err := buildOverlayTest(t, b, meta.Dir, tmp, files)
	if err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(tmp, "result")
	t.Setenv(boundaryResult, result)
	if outcome, diagnostic := runSelection(t, structDir, bin, "TestFrameBoundary"); outcome != "pass" {
		t.Fatal(outcome, diagnostic)
	}
	state, err := os.ReadFile(result)
	if err != nil || string(state) != "pass" {
		t.Fatal("compiled test result", string(state), err)
	}
}

func TestCompiledFrameExpansion(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	for _, tc := range []struct{ name, helper string }{
		{"DeepSum", "sumDepth"}, {"Recursion", "descend"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			inline := fixedWithModel(t, fn)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			t.Logf("Go source with model adapter: %d bytes inline, %d bytes explicit", len(inline), len(code))
			if tc.name == "DeepSum" && len(code) >= len(inline) {
				t.Fatal("shared recursive body should shrink the deep expansion")
			}
		})
	}
}

func TestCompiledFrameDiagnostics(t *testing.T) {
	pkg := fixturePackage(structDir)
	t.Run("Absent", func(t *testing.T) {
		fn := pkg(t).Func("BranchLoop")
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitFixedCalls(fn, &a, pkg(t).Func("maybeFault")); err == nil {
			t.Fatal("accepted missing frame target")
		}
	})
	t.Run("ClosureResult", func(t *testing.T) {
		fn := pkg(t).Func("Closures")
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitFixedCalls(fn, &a, pkg(t).Func("counter")); err == nil {
			t.Fatal("accepted a closure in a return register")
		}
	})
	for _, tc := range []struct{ name, helper string }{
		{"BadDepth", "descend"}, {"TooDeep", "descend"},
		{"Mutual", "indirect"}, {"Increasing", "wrong"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			a, err := analyze(fn, ModelConfig{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := emitFixedCalls(fn, &a, pkg(t).Func(tc.helper)); !diagnosticAt(err, "recursive.go", 0) {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

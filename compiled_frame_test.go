package schedtest

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

//go:embed internal/compilertest/structcase/_checks/frame_boundary.go
var probeFrameBoundary []byte

//go:embed internal/compilertest/structcase/_checks/frame_fault.go
var probeFrameFault []byte

// Select the concrete instantiation called by the actor. Forcing a
// helper that isn't there must fail instead of testing inline code twice.
func frameCode(t *testing.T, fn, target *ssa.Function) []byte {
	t.Helper()
	if target == nil {
		t.Fatal("missing frame target")
	}
	for _, actor := range fn.AnonFuncs {
		for _, b := range actor.Blocks {
			for _, ins := range b.Instrs {
				call, ok := ins.(*ssa.Call)
				if !ok {
					continue
				}
				if f := call.Call.StaticCallee(); f != nil && f.Origin() == target {
					target = f
				}
			}
		}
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
	if err := writePackageMachines(pkg, meta, tmp, files, frames, setupRoots(pkg)); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(t.TempDir(), "probe.go")
	writeTestFile(t, fixture, probeFrameBoundary)
	files[filepath.Join(meta.Dir, "frame_boundary_test.go")] = fixture
	bin, err := buildOverlayTest(t, b, meta, tmp, files)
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

func TestCompiledRecursiveFrames(t *testing.T) {
	pkg := fixturePackage(dynamicDir)
	for _, tc := range []struct {
		name, helper             string
		states, steps, runs, all int
	}{
		{"recursiveFrames", "nested", 10, 13, 4, 4},
		{"handoffFrames", "receiveAt", 14, 23, 10, 18},
		{"closedFrames", "receiveAt", 4, 5, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			code := frameCode(t, fn, pkg(t).Func(tc.helper))
			checkCompiledGraph(t, dynamicDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
		})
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
			if _, err := emitFixedCalls(fn, &a, pkg(t).Func(tc.helper)); err == nil || !strings.Contains(err.Error(), "recursive.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

package schedtest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// Build the selected machines together. A direct machine test alone
// cannot catch lost frame selection or a collision during registration.
func TestCompiledFrameBoundary(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	b := gosource.Build{Context: t.Context()}
	meta, err := b.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	pkg := loadTestPackage(t, dir)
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
	fixture, err := filepath.Abs("internal/ssac/testdata/fixed/frameboundary.txt")
	if err != nil {
		t.Fatal(err)
	}
	files[filepath.Join(meta.Dir, "frame_boundary_test.go")] = fixture
	bin, err := buildOverlayTest(t, b, meta, tmp, files)
	if err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(tmp, "result")
	t.Setenv(boundaryResult, result)
	if outcome, diagnostic := runSelection(t, dir, bin, "TestFrameBoundary"); outcome != "pass" {
		t.Fatal(outcome, diagnostic)
	}
	state, err := os.ReadFile(result)
	if err != nil || string(state) != "pass" {
		t.Fatal("compiled test result", string(state), err)
	}
}

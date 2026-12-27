package schedtest

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

// TestStudyFixedCoverage measures source coverage separately from
// runtime agreement. Each accepted setup gets its own test binary
// because the fixed emitter uses the same declarations for every world.
func TestStudyFixedCoverage(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_COVERAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_COVERAGE to build fixed snapshots for discovered scenarios")
	}
	dirs, err := filepath.Glob("examples/*")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range append(dirs, "internal/modeltest") {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.IsDir() {
			t.Run(dir, func(t *testing.T) { studyFixedPackage(t, dir) })
		}
	}
}

func studyFixedPackage(t *testing.T, dir string) {
	pkg := studyPackage(t, dir)
	programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
	defer programScopes.Delete(pkg.Prog)
	var roots []*ssa.Function
	visitScenarios(pkg, func(fn *ssa.Function) {
		// Exclude case inputs, open generics and captured values
		// supplied by the test. No setup is executed by this survey.
		if len(fn.Params) == 1 && fn.Signature.Results().Len() == 0 && fn.TypeParams().Len() == 0 && len(fn.FreeVars) == 0 {
			roots = append(roots, fn)
		}
	})
	slices.SortFunc(roots, func(a, b *ssa.Function) int { return cmp.Compare(a.Pos(), b.Pos()) })
	var analyzed, built int
	for _, fn := range roots {
		if !studyAnalyzes(fn) {
			continue
		}
		analyzed++
		src, err := ssac.Fixed(fn)
		if err != nil {
			t.Log("rejected", err)
			continue
		}
		t.Run(fn.String(), func(t *testing.T) {
			over := map[string]string{}
			guardRunners(t, over)
			studyBuild(t, dir, src, over)
			built++
		})
	}
	t.Logf("%s setups %d analyzed %d built %d", dir, len(roots), analyzed, built)
}

// Analysis can report a model limitation by panic during discovery.
// Keep that recovery separate from the emitter and the compiler.
func studyAnalyzes(fn *ssa.Function) bool {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(limitation); !ok {
				panic(r)
			}
		}
	}()
	_, err := analyze(fn, ModelConfig{})
	return err == nil
}

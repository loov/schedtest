package schedtest

import (
	"slices"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestAnalyzeBuildsPackages checks that analysis builds the package of every
// function it visits before it reads the body, also while other analyses
// of the same program run.
func TestAnalyzeBuildsPackages(t *testing.T) {
	const dir = "internal/modeltest"
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := meta.TestFiles("invariant_scope_test.go")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := loadPackage(meta, paths)
	if err != nil {
		t.Fatal(err)
	}

	// An initializer reaches SetHook through two packages. The walk over
	// initialization code must not depend on which one it builds first.
	inner := pkg.Prog.ImportedPackage("github.com/loov/schedtest/internal/modeltest/testdata/relay/inner")
	var a analysis
	if !slices.Contains(a.scope(inner).init, inner.Func("SetHook")) {
		t.Error("initialization code misses SetHook")
	}

	root := pkg.Func("TestTypeInvariantOtherPackage").AnonFuncs[0]
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			a, err := analyze(root, ModelConfig{})
			if err != nil {
				t.Error(err)
			}
			for _, fn := range a.functions {
				if len(fn.Blocks) == 0 {
					t.Errorf("%s has no body", fn)
				}
			}
		})
	}
	wg.Wait()
}

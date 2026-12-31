package schedtest

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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

	// Exercise the shared declaration cache concurrently on first use.
	programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
	defer programScopes.Delete(pkg.Prog)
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

// TestLibraryVersions loads packages from two modules that use different
// versions of a library the compiler loads from source.
func TestLibraryVersions(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"One", "Two"} {
		dir := t.TempDir()
		for name, text := range map[string]string{
			"go.mod": "module example.test/lib\n\ngo 1.27.0\nrequire (\n\tgithub.com/loov/schedtest v0.0.0\n\tgolang.org/x/sync v0.0.0\n)\n" +
				"replace github.com/loov/schedtest => " + strconv.Quote(root) + "\nreplace golang.org/x/sync => ./sync\n",
			"lib.go":                      "package lib\nimport \"golang.org/x/sync/semaphore\"\nimport _ \"github.com/loov/schedtest\"\nvar _ = semaphore." + version + "\n",
			"sync/go.mod":                 "module golang.org/x/sync\n\ngo 1.27.0\n",
			"sync/semaphore/semaphore.go": "package semaphore\nconst " + version + " = 1\n",
		} {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		meta, err := gosource.List(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := loadPackage(meta, []string{filepath.Join(dir, "lib.go")}); err != nil {
			t.Error(err)
		}
	}
}

type octetParam interface{ ~uint8 }

type paramBox[T any] struct{ N T }

func wrapsAround[T octetParam](s *Scenario) {
	type local struct{ N T }
	for _, setup := range []func(*Scenario){
		func(s *Scenario) { s.Go("", func(*Actor) { var n T; n++; _ = n }) },
		func(s *Scenario) { s.Go("", func(*Actor) { keepValue(new(paramBox[T])) }) },
		func(s *Scenario) { s.Go("", func(*Actor) { keepValue(new(local)) }) },
		func(s *Scenario) { s.Go("", func(*Actor) { _ = make(map[string][]*T) }) },
		func(s *Scenario) { s.Go("", func(*Actor) { var f func() [2]T; _ = f == nil }) },
	} {
		setup(s)
	}
}

func keepValue(any) {}

var _ = wrapsAround[uint8] // keep the instantiation available to SSA

// TestAnalyzeTypeParameters checks that analysis refuses instructions whose
// types still have type parameters, even if a caller hands it the body of
// a generic function.
func TestAnalyzeTypeParameters(t *testing.T) {
	meta, err := gosource.List(".")
	if err != nil {
		t.Fatal(err)
	}
	paths, err := meta.TestFiles("model_analyze_test.go")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := loadPackage(meta, paths)
	if err != nil {
		t.Fatal(err)
	}
	literals := pkg.Func("wrapsAround").AnonFuncs
	if len(literals) != 5 {
		t.Fatalf("%d literals", len(literals))
	}
	for _, root := range literals {
		if _, err := analyze(root, ModelConfig{}); err == nil || !strings.Contains(err.Error(), "type parameters without type arguments") {
			t.Errorf("%s: %v", root, err)
		}
	}
}

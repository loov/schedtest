package schedtest

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// TestTrimmedPackage checks the import path taken from -trimpath file names,
// including files of a dependency module that carry its version.
func TestTrimmedPackage(t *testing.T) {
	for source, want := range map[string]string{
		"example.com/m/pkg/a_test.go":        "example.com/m/pkg",
		"example.com/dep@v1.2.3/pkg/a.go":    "example.com/dep/pkg",
		"example.com/dep@v1.2.3/a.go":        "example.com/dep",
		"example.com/dep/v2@v2.0.1/sub/a.go": "example.com/dep/v2/sub",
	} {
		if got := trimmedPackage(source); got != want {
			t.Errorf("%s: got %s, want %s", source, got, want)
		}
	}
}

// A line directive hides both the file and the line. Two literals in a
// method share a physical line, and both files use the same byte offsets.
func TestScenarioOffsets(t *testing.T) {
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(meta.Dir, "a.go")
	second := filepath.Join(meta.Dir, "b.go")
	const source = `package modeltest
import st "github.com/loov/schedtest"
//line generated.go:100
func setupA(*st.Scenario) {}
type receiverA struct{}
func (receiverA) run() {
	_, _ = func(*st.Scenario) {}, func(*st.Scenario, *int) {}
}
`
	load := func(prefix string) *ssa.Package {
		pkg, err := loadOverlay(meta, []string{first, second}, map[string][]byte{
			first:  []byte(prefix + source),
			second: []byte(strings.ReplaceAll(source, "A", "B")),
		})
		if err != nil {
			t.Fatal(err)
		}
		return pkg
	}
	pkg := load("")
	cache := newScopes(pkg.Prog)
	cache.offsets = scenarioOffsets(pkg)
	programScopes.Store(pkg.Prog, cache)
	defer programScopes.Delete(pkg.Prog)
	if len(cache.offsets) != 6 {
		t.Fatal(len(cache.offsets))
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for key, fn := range cache.offsets {
				if scenarioAt(pkg, key.file, key.offset) != fn {
					t.Error(key)
				}
			}
		})
	}
	wg.Wait()
	edited := load("\n")
	start := strings.Index(source, "setupA")
	if scenarioAt(pkg, first, start) != pkg.Func("setupA") ||
		scenarioAt(pkg, second, start) != pkg.Func("setupB") ||
		scenarioAt(edited, first, start) != nil ||
		scenarioAt(edited, first, start+1) != edited.Func("setupA") {
		t.Fatal("wrong package or physical position")
	}
}

// Inputs and execution limits belong to a machine, while one source
// configuration has a single immutable call graph in the test child.
func TestManagedBindingGraph(t *testing.T) {
	setup := func(s *Scenario, n int) {
		s.Go("choose", func(a *Actor) { a.Choose("n", n) })
	}
	compile := func(t *testing.T, n int, cfg ModelConfig) *program {
		t.Helper()
		m, err := CompileCaseWithConfig(cfg, n, setup)
		if err != nil {
			t.Fatal(err)
		}
		if m.model == nil || len(m.model.functions) == 0 {
			t.Fatal("missing managed graph")
		}
		if m.model.stepLimit != cfg.MaxInstructions || m.model.input.Int() != int64(n) || m.model.sharedMemory != cfg.SharedMemory {
			t.Fatal("wrong model inputs or limits")
		}
		if _, err := m.Explore(Options{}); err != nil {
			t.Fatal(err)
		}
		return m.model
	}
	base := compile(t, 2, ModelConfig{MaxInstructions: 10000})
	for _, n := range []int{3, 5, 7, 9} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			p := compile(t, n, ModelConfig{Mode: ModelReference, MaxInstructions: 10000 + n})
			if p == base || &p.functions[0] != &base.functions[0] {
				t.Error("expected a fresh machine sharing the analyzed graph")
			}
		})
	}
	shared := compile(t, 3, ModelConfig{MaxInstructions: 20000, SharedMemory: true})
	if &base.functions[0] == &shared.functions[0] {
		t.Error("shared memory reused the ordinary graph")
	}
	if _, err := CompileCaseWithConfig(ModelConfig{MaxInstructions: -1}, 4, setup); err == nil {
		t.Error("cached graph skipped limit validation")
	}
}

// An overlay may select several setups from one parsed file. Switching
// edits must release the cache's reference to the old SSA program without
// invalidating any machine still using it.
func TestEditedGraphLifetime(t *testing.T) {
	const dir = "internal/ssac/testdata/linepaths"
	pkg := loadTestPackage(t, dir)
	source := offsetOf(pkg.Func("first")).file
	data, err := (gosource.Build{Context: t.Context()}).ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	load := func(name, suffix string) *managedGraph {
		t.Helper()
		v, err := sourceConfig(ModelConfig{Overlay: map[string][]byte{source: []byte(string(data) + suffix)}})
		if err != nil {
			t.Fatal(err)
		}
		key := compiledRoot{source: source, offset: offsetOf(pkg.Func(name)).offset, variant: v.id}
		g, err := key.graph(v.config)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	first := load("first", "")
	if again := load("first", ""); first != again {
		t.Error("reanalyzed an unchanged edit")
	}
	if other := load("second", ""); other.root == first.root || other.root.Prog != first.root.Prog {
		t.Error("setups of one edit should share the package only")
	}
	next := load("first", "\n")
	if next.root.Prog == first.root.Prog || load("first", "").root.Prog == first.root.Prog {
		t.Error("kept an earlier overlay program in the cache")
	}
	if _, cached := programScopes.Load(first.root.Prog); cached {
		t.Error("global cache retained an edited program")
	}
}

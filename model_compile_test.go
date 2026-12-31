package schedtest

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/modelruntime"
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
import "github.com/loov/schedtest"
//line generated.go:100
func setupA(*schedtest.Scenario) {}
type receiverA struct{}
func (receiverA) run() {
	_, _ = func(*schedtest.Scenario) {}, func(*schedtest.Scenario, *int) {}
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
	sites := scenarioOffsets(pkg)
	if len(sites) != 6 {
		t.Fatal(len(sites))
	}
	edited := load("\n")
	changed := scenarioOffsets(edited)
	start := strings.Index(source, "setupA")
	if sites[scenarioOffset{first, start}] != pkg.Func("setupA") ||
		sites[scenarioOffset{second, start}] != pkg.Func("setupB") ||
		changed[scenarioOffset{first, start}] != nil ||
		changed[scenarioOffset{first, start + 1}] != edited.Func("setupA") {
		t.Fatal("wrong package or physical position")
	}
}

// Inputs and execution limits belong to a machine, while one source
// configuration has a single immutable call graph in the test child.
func TestManagedBindingGraph(t *testing.T) {
	setup := func(s *Scenario, n int) {
		s.Go("choose", func(a *Actor) { a.Choose("n", n) })
	}
	compile := func(t *testing.T, n int, cfg ModelConfig) *modelExecution {
		t.Helper()
		m, err := cfg.CompileCase(n, setup)
		if err != nil {
			t.Fatal(err)
		}
		if managed(m) == nil || len(managed(m).functions) == 0 {
			t.Fatal("missing managed graph")
		}
		if managed(m).stepLimit != cfg.MaxInstructions || managed(m).input.Int() != int64(n) || managed(m).sharedMemory != cfg.SharedMemory {
			t.Fatal("wrong model inputs or limits")
		}
		stats, err := m.Explore(Options{Exhaustive: true})
		if err != nil || !stats.Complete || stats.Runs != n {
			t.Fatalf("input %d: got %+v, %v", n, stats, err)
		}
		return managed(m)
	}
	base := compile(t, 2, ModelConfig{MaxInstructions: 10000})
	ref := managed(base.fullCopy())
	if ref.compiledProgram == base.compiledProgram || &ref.functions[0] != &base.functions[0] {
		t.Fatal("reference must share the source graph and bind its own code")
	}
	for _, n := range []int{3, 5, 7, 9} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			for _, mode := range []ModelMode{ModelOptimized, ModelReference, ModelCompare} {
				p := compile(t, n, ModelConfig{Mode: mode, MaxInstructions: 10000 + n})
				want := base
				if mode != ModelOptimized {
					want = ref
				}
				if p == want || p.compiledProgram != want.compiledProgram || &p.list[0] == &want.list[0] {
					t.Fatalf("mode %d: expected private execution with shared code", mode)
				}
				for i, f := range p.list {
					if len(f.keep) > 0 && &f.keep[0] == &want.list[i].keep[0] {
						t.Fatalf("mode %d: shared saved registers for %s", mode, f.fn)
					}
				}
			}
		})
	}
	shared := compile(t, 3, ModelConfig{MaxInstructions: 20000, SharedMemory: true})
	if &base.functions[0] == &shared.functions[0] {
		t.Error("shared memory reused the ordinary graph")
	}
	if _, err := (ModelConfig{MaxInstructions: -1}).CompileCase(4, setup); err == nil {
		t.Error("cached graph skipped limit validation")
	}
}

// An overlay may select several setups from one parsed file. Switching
// edits must release the cache's reference to the old SSA program without
// invalidating any machine still using it.
func TestEditedGraphLifetime(t *testing.T) {
	const dir = "internal/compiler/testdata/linepaths"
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
		t.Error("setups of one edit should share the same package")
	} else if &other.analysis.overlay[source][0] != &first.analysis.overlay[source][0] {
		t.Error("setups of one edit copied the source lines")
	}
	next := load("first", "\n")
	if next.root.Prog == first.root.Prog || load("first", "").root.Prog == first.root.Prog {
		t.Error("kept an earlier overlay program in the cache")
	}
	if _, cached := programScopes.Load(first.root.Prog); cached {
		t.Error("global cache retained an edited program")
	}
}

func TestGraphCache(t *testing.T) {
	var cache onceCache[string, *int]
	results := make([]*int, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			results[i], _ = cache.get("root", func() (*int, error) { return new(int), nil })
		})
	}
	wg.Wait()
	for _, p := range results {
		if p == nil || p != results[0] {
			t.Fatal("concurrent loads did not share the result")
		}
	}
	// A warm lookup should not retain a closure or the config it captures.
	cfg := ModelConfig{MaxInstructions: 1}
	if n := testing.AllocsPerRun(100, func() {
		cache.get("root", func() (*int, error) { return new(cfg.MaxInstructions), nil })
	}); n != 0 {
		t.Errorf("warm lookup allocated %g times", n)
	}

	// Analysis can panic with a model limitation. Waiting callers must
	// see the same failure, never a successful zero result.
	for range 2 {
		func() {
			defer func() {
				if _, ok := recover().(modelruntime.Limitation); !ok {
					t.Error("lost limitation")
				}
			}()
			cache.get("bad", func() (*int, error) { panic(modelruntime.Limitation("bad instruction")) })
		}()
	}
}

func TestMissingCompiledGraph(t *testing.T) {
	setup := func(*Scenario) {}
	if _, err := (ModelConfig{}).prepareMachine(setup, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "Run") {
		t.Fatalf("missing compiled graph: %v", err)
	}
}

package schedtest

import (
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

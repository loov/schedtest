package schedtest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// The coverage survey records one result per source site. The package
// study records one per test invocation, which can use several sites.
type inventoryResult struct {
	Package     string
	Declaration string
	Subtest     string `json:",omitempty"`
	File        string
	Line        int
	Column      int
	Config      string
	Fixture     string `json:",omitempty"`
	Input       string `json:",omitempty"`
	Outcome     string
	Diagnostic  string `json:",omitempty"`
}

func inventorySite(fn *ssa.Function) inventoryResult {
	pos := fn.Prog.Fset.Position(fn.Pos())
	return inventoryResult{
		Package: fn.Pkg.Pkg.Path(), Declaration: fn.RelString(fn.Pkg.Pkg),
		File: filepath.Base(pos.Filename), Line: pos.Line, Column: pos.Column,
		Config: "default",
	}
}

// A named fixture can move. For the uncurated survey, a moved literal
// needs review. Reusing an SSA closure number could hide a lost site.
type inventoryKey struct {
	pkg, config, fixture, input, file string
	line, column                      int
}

func (r inventoryResult) key() inventoryKey {
	k := inventoryKey{pkg: r.Package, config: r.Config, fixture: r.Fixture, input: r.Input}
	if r.Fixture == "" {
		k.file, k.line, k.column = r.File, r.Line, r.Column
	}
	return k
}

type testInventory []inventoryResult

func (results testInventory) index() (map[inventoryKey]string, error) {
	out := make(map[inventoryKey]string, len(results))
	for _, r := range results {
		k := r.key()
		if k.pkg == "" || k.config == "" || k.fixture == "" && (k.file == "" || k.line == 0) {
			return nil, fmt.Errorf("incomplete study result for %q", r.Declaration)
		}
		if _, ok := out[k]; ok {
			return nil, fmt.Errorf("duplicate study result for %+v", k)
		}
		switch r.Outcome {
		case "built", "standalone", "pass", "expected-rejection", "expected-violation",
			"analysis-error", "model-limit", "rejected", "build-failure", "missing", "skip", "mismatch":
		default:
			return nil, fmt.Errorf("unknown study outcome %q for %+v", r.Outcome, k)
		}
		out[k] = r.Outcome
	}
	return out, nil
}

func (results testInventory) compare(previous testInventory) error {
	now, err := results.index()
	if err != nil {
		return err
	}
	if _, err := previous.index(); err != nil {
		return err
	}
	for _, r := range previous {
		got, ok := now[r.key()]
		switch r.Outcome {
		case "built", "standalone", "pass", "expected-rejection", "expected-violation":
		case "rejected", "model-limit":
			// Named corpus tests must stay in the selection even when
			// unsupported. Source surveys only pin successful sites.
			if r.Fixture == "" || got == "pass" {
				continue
			}
		default:
			continue
		}
		if got == r.Outcome {
			continue
		}
		if !ok {
			got = "missing"
		}
		name := r.Declaration
		if r.Subtest != "" {
			name += "/" + r.Subtest
		}
		if name == "" {
			name = r.Fixture
		}
		return fmt.Errorf("%s %s:%d:%d %s (config=%q input=%q) changed from %s to %s",
			r.Package, r.File, r.Line, r.Column, name, r.Config, r.Input, r.Outcome, got)
	}
	return nil
}

// Write failed runs too. Use separate directories for a new inventory
// and its baseline so a failed run cannot overwrite the comparison.
func (results testInventory) report(t *testing.T, name string) {
	t.Helper()
	var previous testInventory
	base := os.Getenv("SCHEDTEST_STUDY_BASELINE")
	if base != "" {
		data, err := os.ReadFile(filepath.Join(base, name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &previous); err != nil {
			t.Fatal(err)
		}
		if len(previous) == 0 {
			t.Fatal("empty study baseline")
		}
	}
	if err := results.compare(previous); err != nil {
		t.Error(err)
	}
	if dir := os.Getenv("SCHEDTEST_STUDY_INVENTORY"); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".json")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		err = enc.Encode(results)
		closeErr := f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
		t.Logf("%d study results in %s", len(results), path)
	}
}

func TestCompiledInventory(t *testing.T) {
	built := inventoryResult{Package: "pkg", Config: "default", File: "setup.go", Line: 10, Column: 1, Outcome: "built"}
	rejected := built
	rejected.Column++
	rejected.Outcome = "rejected"
	previous := testInventory{built, rejected}
	lost, added := built, rejected
	lost.Outcome, added.Outcome = "rejected", "built"
	if (testInventory{lost, added}).compare(previous) == nil {
		t.Fatal("one new build hid a lost build")
	}
	if (testInventory{built, added}).compare(previous) != nil {
		t.Fatal("an additional build broke the comparison")
	}
	fixture := inventoryResult{Package: "pkg", Config: "default", Fixture: "probe", Input: "seed=3", Outcome: "expected-violation"}
	moved := fixture
	moved.Line++
	if err := (testInventory{moved}).compare(testInventory{fixture}); err != nil {
		t.Fatal(err)
	}
	other := fixture
	other.Input = "seed=4"
	verified := fixture
	verified.Declaration, verified.Subtest = "TestProbe", "row"
	verified.Config = "default,Verify"
	for _, now := range []testInventory{nil, {other}, {verified}, {fixture, fixture}} {
		if now.compare(testInventory{fixture}) == nil {
			t.Fatalf("accepted a missing or duplicated invocation: %v", now)
		}
	}
	skipped := verified
	skipped.Outcome = "skip"
	err := (testInventory{fixture, skipped}).compare(testInventory{fixture, verified})
	if err == nil || !strings.Contains(err.Error(), "TestProbe/row") || !strings.Contains(err.Error(), verified.Config) {
		t.Fatalf("lost subtest or configuration in comparison: %v", err)
	}
	t.Setenv("SCHEDTEST_STUDY_BASELINE", "")
	t.Setenv("SCHEDTEST_STUDY_INVENTORY", t.TempDir())
	previous.report(t, "sample")
	t.Setenv("SCHEDTEST_STUDY_BASELINE", os.Getenv("SCHEDTEST_STUDY_INVENTORY"))
	t.Setenv("SCHEDTEST_STUDY_INVENTORY", t.TempDir())
	testInventory{built, added}.report(t, "sample")
}

func TestCompiledCorpusSelection(t *testing.T) {
	for _, outcome := range []string{"rejected", "model-limit"} {
		row := inventoryResult{Package: "pkg", Config: "compiled", Fixture: "TestProgram", Outcome: outcome}
		previous := testInventory{row}
		passed, other, changed := row, row, row
		passed.Outcome = "pass"
		other.Package = "other"
		changed.Outcome = "skip"
		for _, now := range []testInventory{nil, {other}, {changed}} {
			if err := now.compare(previous); err == nil {
				t.Errorf("lost %s fixture in %v", outcome, now)
			}
		}
		for _, now := range []testInventory{previous, {passed}} {
			if err := now.compare(previous); err != nil {
				t.Error(err)
			}
		}
	}
}

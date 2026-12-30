package schedtest

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var corpusTests = []string{"TestGoCorpus", "TestGoStdlib", "TestXSyncCorpus"}

func TestCompiledCorpus(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_CORPUS") == "" {
		t.Skip("set SCHEDTEST_STUDY_CORPUS to compile the Go corpus")
	}
	for _, name := range corpusTests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), "go", "test", "-tags="+boundaryTag, "-json", "-count=1", "-timeout=30m", "-run", "^"+name+"$", ".")
			report := filepath.Join(t.TempDir(), "results.json")
			cmd.Env = append(os.Environ(), "SCHEDTEST_CORPUS_REPORT="+report)
			outcome, log := collectTestResult(cmd, modelDir, name)
			if outcome != "pass" {
				t.Fatalf("%s: %s", outcome, log)
			}
			data, err := os.ReadFile(report)
			if err != nil {
				t.Fatal(err)
			}
			var rows testInventory
			if err := json.Unmarshal(data, &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) == 0 {
				t.Fatal("empty corpus report")
			}
			counts := map[string]int{}
			for i := range rows {
				r := &rows[i]
				r.Config = "RunWithVariants"
				r.Fixture = r.Declaration
				counts[r.Outcome]++
			}
			slices.SortFunc(rows, func(a, b inventoryResult) int {
				if a.Package != b.Package {
					return strings.Compare(a.Package, b.Package)
				}
				return strings.Compare(a.Declaration, b.Declaration)
			})
			t.Logf("%d native passes, %d model matches, %d rejections, %d model limits", len(rows), counts["pass"], counts["rejected"], counts["model-limit"])
			rows.report(t, name)
		})
	}
}

// The corpus drivers build their own binaries. Every other test and
// fuzz seed belongs to the workflow audit, including newly added ones.
const modelTestList = "^(Test|Fuzz)"

func modelWorkflows(list string) []string {
	var names []string
	for line := range strings.Lines(list) {
		name := strings.TrimSpace(line)
		if (strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz")) && !slices.Contains(corpusTests, name) {
			names = append(names, name)
		}
	}
	return names
}

func TestModelWorkflows(t *testing.T) {
	list := "TestSum\nTestGoCorpus\nTestGoStdlib\nTestXSyncCorpus\nTestGoCorpusExtra\nFuzzSum\nok  pkg  0.1s\n"
	want := []string{"TestSum", "TestGoCorpusExtra", "FuzzSum"}
	if got := modelWorkflows(list); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Run the model workflows through the same variant builder as the
// full package audit. The examples already call Run directly.
func TestCompiledWorkflows(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_WORKFLOWS") == "" {
		t.Skip("set SCHEDTEST_STUDY_WORKFLOWS to compare model callers")
	}
	var rows testInventory
	add := func(pkg, name, outcome string) {
		decl, sub, _ := strings.Cut(name, "/")
		rows = append(rows, inventoryResult{
			Package: pkg, Declaration: decl, Subtest: sub, Fixture: name,
			Config: "workflow", Outcome: outcome,
		})
	}
	t.Run("model", func(t *testing.T) {
		cmd := exec.CommandContext(t.Context(), "go", "test", "-tags="+boundaryTag, "-list", modelTestList, "./internal/modeltest")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		for name := range runDeclaredVariants(t, modelWorkflows(string(out))) {
			add("github.com/loov/schedtest/internal/modeltest", name, "pass")
		}
	})
	t.Run("examples", func(t *testing.T) {
		results := runTestWorkflows(t, "./examples/...")
		if len(results) == 0 {
			t.Fatal("no example workflows")
		}
		for name, result := range results {
			add(name.pkg, name.test, result)
			if result != "pass" {
				t.Errorf("%s/%s: %s", name.pkg, name.test, result)
			}
		}
	})
	slices.SortFunc(rows, func(a, b inventoryResult) int {
		if a.Package != b.Package {
			return strings.Compare(a.Package, b.Package)
		}
		return strings.Compare(a.Fixture, b.Fixture)
	})
	rows.report(t, "workflows")
}

type testWorkflow struct{ pkg, test string }

func runTestWorkflows(t *testing.T, pkg string) map[testWorkflow]string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-timeout=15m", pkg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, runErr := cmd.Output()
	dec := json.NewDecoder(bytes.NewReader(data))
	result := map[testWorkflow]string{}
	records := map[testWorkflow]*strings.Builder{}
	var passed, skipped int
	for dec.More() {
		var ev struct{ Package, Action, Test, Output string }
		if err := dec.Decode(&ev); err != nil {
			t.Fatal(err)
		}
		key := testWorkflow{ev.Package, ev.Test}
		switch ev.Action {
		case "output", "build-output":
			if records[key] == nil {
				records[key] = new(strings.Builder)
			}
			records[key].WriteString(ev.Output)
		case "fail":
			if log := records[key]; log != nil {
				t.Log(key, log.String())
			}
		case "skip", "pass":
			if ev.Test != "" {
				result[key] = ev.Action
				if !strings.Contains(ev.Test, "/") {
					if ev.Action == "pass" {
						passed++
					} else {
						skipped++
					}
				}
			}
		}
	}
	if runErr != nil {
		t.Fatal(pkg, runErr, stderr.String())
	}
	t.Log(pkg, "top-level passes", passed, "skips", skipped)
	return result
}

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

func TestStudyCorpus(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_CORPUS") == "" {
		t.Skip("set SCHEDTEST_STUDY_CORPUS to compile the Go corpus")
	}
	for _, name := range []string{"TestGoCorpus", "TestGoStdlib", "TestXSyncCorpus"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-timeout=30m", "-run", "^"+name+"$", ".")
			report := filepath.Join(t.TempDir(), "results.json")
			cmd.Env = append(os.Environ(), "SCHEDTEST_CORPUS_REPORT="+report)
			outcome, log := studyTestResult(cmd, "internal/modeltest", name)
			if outcome != "pass" {
				t.Fatalf("%s: %s", outcome, log)
			}
			data, err := os.ReadFile(report)
			if err != nil {
				t.Fatal(err)
			}
			var rows studyInventory
			if err := json.Unmarshal(data, &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) == 0 {
				t.Fatal("empty corpus report")
			}
			counts := map[string]int{}
			for i := range rows {
				r := &rows[i]
				r.Config = "RunTestWithVariants"
				r.Fixture = r.Declaration
				counts[r.Outcome]++
			}
			slices.SortFunc(rows, func(a, b studyResult) int {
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

const workflowPattern = "^Test.*(Binding|Case|Linear|History|Script|Overlay|Replac|Shared|Timer|Alias|Suspend|Contract|Replay|Panic|Cancel|Select|Recover|Channel|Mutex|Checkpoint|Reduce|Budget|Inline)"

// Run the model workflows through the same variant builder as the
// full package audit. The examples already call RunTest directly.
func TestStudyWorkflows(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_WORKFLOWS") == "" {
		t.Skip("set SCHEDTEST_STUDY_WORKFLOWS to compare model callers")
	}
	var rows studyInventory
	add := func(pkg, name, outcome string) {
		decl, sub, _ := strings.Cut(name, "/")
		rows = append(rows, studyResult{
			Package: pkg, Declaration: decl, Subtest: sub, Fixture: name,
			Config: "workflow", Outcome: outcome,
		})
	}
	t.Run("model", func(t *testing.T) {
		cmd := exec.CommandContext(t.Context(), "go", "test", "-list", workflowPattern, "./internal/modeltest")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		var names []string
		for line := range strings.Lines(string(out)) {
			if strings.HasPrefix(line, "Test") {
				names = append(names, strings.TrimSpace(line))
			}
		}
		if len(names) == 0 {
			t.Fatal("no model workflows")
		}
		for name := range studyDeclared(t, names) {
			add("github.com/loov/schedtest/internal/modeltest", name, "pass")
		}
	})
	t.Run("examples", func(t *testing.T) {
		edits := map[string]string{}

		results := runStudyWorkflows(t, edits, "compiled", "./examples/...")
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
	slices.SortFunc(rows, func(a, b studyResult) int {
		if a.Package != b.Package {
			return strings.Compare(a.Package, b.Package)
		}
		return strings.Compare(a.Fixture, b.Fixture)
	})
	rows.report(t, "workflows")
}

type studyWorkflow struct{ pkg, test string }

func runStudyWorkflows(t *testing.T, edits map[string]string, label, pkg string) map[studyWorkflow]string {
	t.Helper()
	buf, err := json.Marshal(map[string]any{"Replace": edits})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "overlay.json")
	studyWrite(t, file, buf)

	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", "-timeout=15m", "-overlay="+file, "-run", workflowPattern, pkg)
	var stderr bytes.Buffer
	// Forward traps to children launched by RunTest as well.
	cmd.Env = append(os.Environ(), "GOFLAGS="+os.Getenv("GOFLAGS")+" \"-overlay="+file+"\"")
	cmd.Stderr = &stderr
	data, runErr := cmd.Output()
	dec := json.NewDecoder(bytes.NewReader(data))
	result := map[studyWorkflow]string{}
	records := map[studyWorkflow]*strings.Builder{}
	var passed, skipped int
	for dec.More() {
		var ev struct{ Package, Action, Test, Output string }
		if err := dec.Decode(&ev); err != nil {
			t.Fatal(err)
		}
		key := studyWorkflow{ev.Package, ev.Test}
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
		t.Fatal(label, runErr, stderr.String())
	}
	t.Log(label, "top-level passes", passed, "skips", skipped)
	return result
}

// Compare both scheduling modes and every instruction limit with the
// observations from the interpreter at b884ccc1.
func TestStudyDynamic(t *testing.T) {
	const dir = "internal/ssac/testdata/dynamic"
	want, err := os.ReadFile(dir + "/observations.txt")
	if err != nil {
		t.Fatal(err)
	}
	out := studyRun(t, dir, "go", "test", "-count=1", "-run=^TestDynamic$", "-v", ".")
	var got strings.Builder
	for line := range strings.Lines(out) {
		switch word, _, _ := strings.Cut(line, " "); word {
		case "budget", "trace", "search", "failure":
			got.WriteString(line)
		}
	}
	if got.String() != string(want) {
		t.Fatalf("dynamic observations changed\n%s", got.String())
	}
}

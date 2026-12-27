package schedtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestStudyFixedPackage builds every discovered setup together, then
// runs unmodified tests that use the default configuration. A build per
// setup cannot catch a name collision or a misdirected registration.
func TestStudyFixedPackage(t *testing.T) {
	if os.Getenv("SCHEDTEST_STUDY_PACKAGE") == "" {
		t.Skip("set SCHEDTEST_STUDY_PACKAGE to build the modeltest package overlay")
	}
	const dir = "internal/modeltest"
	b := gosource.Build{Context: t.Context()}
	meta, err := b.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	pkg := studyPackage(t, dir)
	var results studyInventory
	t.Cleanup(func() { results.report(t, "package") })
	tmp := t.TempDir()
	files := map[string]string{}
	if err := boundaryFiles(pkg, meta, tmp, files); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d setup registrations", len(files))
	// The production builder adds files without replacing any. Supply
	// the runner traps as the input overlay it would get from go test.
	guards := map[string]string{}
	guardRunners(t, guards)
	data, err := json.Marshal(map[string]any{"Replace": guards})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(tmp, "guards.json")
	studyWrite(t, base, data)
	b.Flags = []string{"-overlay=" + base}
	bin := filepath.Join(tmp, "modeltest.test")
	if err := b.TestBinary(meta.Dir, bin, filepath.Join(tmp, "overlay.json"), boundaryTag, files); err != nil {
		results = append(results, studyResult{Package: meta.ImportPath, Config: "default", Fixture: "package-build", Outcome: "build-failure", Diagnostic: err.Error()})
		t.Fatal(err)
	}
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes", info.Size())
	// Each original test checks its own result, including expected
	// failures. A failing test process is always a mismatch.
	for _, tc := range []struct{ id, name, input, outcome string }{
		{"select-variants", "TestSelectVariants", "variants=0,1", "expected-violation"},
		{"deferred-close", "TestDeferredClose", "", "pass"},
		{"nonblocking-select", "TestNonblockingSelect", "", "pass"},
		{"select-park", "TestSelectCannotPark", "", "pass"},
		{"buffered-handoff", "TestBufferedHandoff", "empty,full", "pass"},
		{"eventually", "TestEventually", "target=0..3", "expected-violation"},
		{"mutable-global", "TestMutableGlobalRace", "", "expected-violation"},
		{"script-predicates", "TestScriptPredicates", "", "pass"},
		{"script-generated", "TestScriptGeneratedPredicate", "initial=true,false", "expected-violation"},
		{"loop-fields", "TestLoopFieldChanges", "", "expected-violation"},
		{"script-initial", "TestScriptInitialPredicate", "", "expected-violation"},
		{"ambiguous-names", "TestAmbiguousNames", "", "expected-rejection"},
		{"unsupported-instruction", "TestUnsupported", "", "expected-rejection"},
	} {
		r := studyResult{Package: meta.ImportPath, Config: "default", Declaration: tc.name}
		fn := pkg.Func(tc.name)
		if fn != nil {
			r = studySite(fn)
		}
		r.Fixture, r.Input, r.Outcome = tc.id, tc.input, "skip"
		t.Run(tc.name, func(t *testing.T) {
			if fn == nil {
				r.Outcome, r.Diagnostic = "missing", "missing model test"
				t.Fatal("missing model test")
			}
			r.Outcome, r.Diagnostic = studyInvocation(t, dir, bin, tc.name)
			if r.Outcome != "pass" {
				t.Fatalf("%s: %s", r.Outcome, r.Diagnostic)
			}
			r.Outcome = tc.outcome
		})
		results = append(results, r)
	}
}

// An empty selection and an explicit Skip both exit successfully.
// Require the named test to start and pass, including its subtests.
func studyInvocation(t *testing.T, dir, bin, name string) (outcome, diagnostic string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin,
		"-test.v=test2json", "-test.run=^"+regexp.QuoteMeta(name)+"$")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	var ran, passed, skipped bool
	var log strings.Builder
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var event struct{ Test, Action, Output string }
		if err := dec.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			return "mismatch", fmt.Sprintf("%v\n%s", err, out)
		}
		log.WriteString(event.Output)
		if event.Test == name {
			switch event.Action {
			case "run":
				ran = true
			case "pass":
				passed = true
			}
		}
		if event.Action == "skip" && event.Test != "" {
			skipped = true
		}
	}
	switch {
	case runErr != nil:
		return "mismatch", fmt.Sprintf("%v\n%s%s", runErr, stderr.String(), log.String())
	case !ran:
		return "missing", log.String()
	case skipped:
		return "skip", log.String()
	case !passed:
		return "mismatch", log.String()
	}
	return "pass", ""
}

func TestStudySelection(t *testing.T) {
	const key = "SCHEDTEST_STUDY_SELECTION_PROBE"
	switch os.Getenv(key) {
	case "pass":
		return
	case "wrong":
		t.Fatal("planted wrong answer")
	case "skip":
		t.Skip()
	case "partial":
		t.Run("case", func(t *testing.T) { t.Skip() })
		return
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ probe, want string }{
		{"pass", "pass"}, {"wrong", "mismatch"}, {"skip", "skip"}, {"partial", "skip"}, {"absent", "missing"},
	} {
		t.Setenv(key, tc.probe)
		name := t.Name()
		if tc.probe == "absent" {
			name += "Missing"
		}
		if got, diagnostic := studyInvocation(t, ".", bin, name); got != tc.want {
			t.Errorf("%s: got %s, want %s\n%s", tc.probe, got, tc.want, diagnostic)
		}
	}
}

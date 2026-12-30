package schedtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/token"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// An empty selection and an explicit Skip both exit successfully.
// Require the named test to start and pass, including its subtests.
func runSelection(t *testing.T, dir, bin, name string) (outcome, diagnostic string) {
	t.Helper()
	// testing matches each slash-delimited component independently.
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = "^" + regexp.QuoteMeta(part) + "$"
	}
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin,
		"-test.v=test2json", "-test.run="+strings.Join(parts, "/"))
	return collectTestResult(cmd, dir, name)
}

// A name in a batch must select one top-level test. Subtest paths
// need a separate filter for each component, as in runSelection.
func topLevelTests(t *testing.T, names []string) string {
	t.Helper()
	if len(names) == 0 {
		t.Fatal("empty test selection")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !token.IsIdentifier(name) || seen[name] {
			t.Fatalf("invalid or duplicate test name %q", name)
		}
		seen[name] = true
	}
	return "^(" + strings.Join(names, "|") + ")$"
}

// Run every test in an overlaid package. The expected tests are assertions
// about what the overlay added. A missing file can leave go test successful.
func checkOverlaySuite(t *testing.T, dir string, names ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", ".")
	result, log := collectTestResult(cmd, dir, names...)
	if result != "pass" {
		t.Fatalf("%s %v: %s\n%s", dir, names, result, log)
	}
}

func collectTestResult(cmd *exec.Cmd, dir string, names ...string) (outcome, diagnostic string) {
	return collectTestEvents(cmd, dir, "pass", map[string]bool{}, names...)
}

// A failed build or a different test can produce the same diagnostic as
// the expected failure. Require the named test to start and fail.
func requireTestFailure(t *testing.T, cmd *exec.Cmd, dir, name string) string {
	t.Helper()
	outcome, log := collectTestEvents(cmd, dir, "fail", map[string]bool{}, name)
	if outcome != "fail" {
		t.Fatalf("%s %s: %s\n%s", dir, name, outcome, log)
	}
	return log
}

func collectTestEvents(cmd *exec.Cmd, dir, want string, matched map[string]bool, names ...string) (outcome, diagnostic string) {
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	var skipped bool
	ran := map[string]bool{}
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
		switch event.Action {
		case "run":
			ran[event.Test] = true
		case want:
			if event.Test != "" {
				matched[event.Test] = true
			}
		}
		if event.Action == "skip" && event.Test != "" {
			skipped = true
		}
	}
	switch {
	case (runErr != nil) != (want == "fail"):
		return "mismatch", fmt.Sprintf("%v\n%s%s", runErr, stderr.String(), log.String())
	case skipped:
		return "skip", log.String()
	}
	for _, name := range names {
		if !ran[name] {
			return "missing", fmt.Sprintf("%s did not run\n%s", name, log.String())
		}
		if !matched[name] {
			return "mismatch", log.String()
		}
	}
	return want, log.String()
}

func TestCompiledSelection(t *testing.T) {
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
	case "comparison":
		t.Run("compiled", func(t *testing.T) {})
		t.Run("compare", func(t *testing.T) { t.Skip("probe") })
		return
	case "row":
		t.Run("item.1", func(t *testing.T) {
			t.Run("ok", func(t *testing.T) {})
			t.Run("ok-extra", func(t *testing.T) { t.Fatal("wrong suffix") })
			t.Run("wrong", func(t *testing.T) { t.Fatal("planted wrong answer") })
		})
		t.Run("itemX1", func(t *testing.T) { t.Fatal("unquoted pattern") })
		t.Run("other-item.1", func(t *testing.T) { t.Fatal("wrong prefix") })
		return
	}
	if os.Getenv(key) != "" {
		t.Fatal("unknown selection probe")
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(key, "wrong")
	for _, tc := range []struct{ name, want string }{
		{t.Name(), "fail"}, {t.Name() + "Missing", "missing"},
	} {
		cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json", "-test.run=^"+t.Name()+"$")
		if got, log := collectTestEvents(cmd, ".", "fail", map[string]bool{}, tc.name); got != tc.want {
			t.Fatalf("%s: got %s, want %s\n%s", tc.name, got, tc.want, log)
		}
	}
	for _, tc := range []struct{ probe, suffix, want, detail string }{
		{"pass", "", "pass", ""},
		{"wrong", "", "mismatch", "planted wrong answer"},
		{"skip", "", "skip", ""},
		{"partial", "", "skip", "/case"},
		{"absent", "Missing", "missing", "Missing"},
		{"row", "/item.1/ok", "pass", ""},
		{"row", "/item.1/wrong", "mismatch", "planted wrong answer"},
		{"row", "/item.1/absent", "missing", "/item.1/absent"},
		{"skip", "/child", "skip", ""},
		{"comparison", "/compare", "skip", "probe"},
		{"comparison", "/removed", "missing", "/removed"},
		{"comparison", "/compiled", "pass", ""},
	} {
		t.Setenv(key, tc.probe)
		name := t.Name() + tc.suffix
		got, diagnostic := runSelection(t, ".", bin, name)
		if got != tc.want || !strings.Contains(diagnostic, tc.detail) {
			t.Errorf("%s %s: got %s, want %s with %q\n%s", tc.probe, name, got, tc.want, tc.detail, diagnostic)
		}
	}
}

func requireTest(t *testing.T, dir, bin, name string) string {
	t.Helper()
	result, log := runSelection(t, dir, bin, name)
	if result != "pass" {
		t.Fatalf("%s %s: %s\n%s", dir, name, result, log)
	}
	return log
}

func runSuite(t *testing.T, dir, bin string, names ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json")
	if result, log := collectTestResult(cmd, dir, names...); result != "pass" {
		t.Fatalf("%s %v: %s\n%s", dir, names, result, log)
	}
}

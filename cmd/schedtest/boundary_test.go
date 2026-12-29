package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// Explore a package pattern with both native and compiled tests. Replay
// selects a single package and can reuse its compiled binary.
func TestCompiledBoundaryOverlay(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "schedtest.exe")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-tags=tool", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	module(t, "mixed", map[string]string{
		// The installed command's own tags must not select test sources.
		"tool_test.go": "//go:build tool\n\npackage mixed\n//schedtest:native unexpected\n",
		"mixed_test.go": `package mixed

import (
	st "github.com/loov/schedtest"
	"testing"
)

func Set(s *st.Scenario) {
	var x int
	s.Go("set", func(a *st.Actor) { x = 1 })
	s.Invariant(func() bool { return x == 0 })
}
func TestNative(t *testing.T) { st.Test(t, Set, st.Options{}) }
func TestSSA(t *testing.T) {
	st.RunTest(t, func(t *testing.T) { st.Check(t, Set, st.Options{}) })
}
`,
		"other/other_test.go": `package other
import ("testing"; st "github.com/loov/schedtest")

func Other(s *st.Scenario) {
	s.Go("other", func(a *st.Actor) { a.Step("start") })
}
func TestSSA(t *testing.T) { st.RunTest(t, func(t *testing.T){ st.Check(t, Other, st.Options{}) }) }
`,
	})
	fail := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), bin, args...).CombinedOutput()
		if e, ok := errors.AsType[*exec.ExitError](err); !ok || e.ExitCode() != 1 {
			t.Fatalf("%s: %v\n%s", args, err, out)
		}
		t.Logf("%s\n%s", args, out)
		return string(out)
	}
	fail("explore", "-run", "TestNative", "-out", "native.json", ".")
	if got := load(t, "native.json"); got.Scheduling != command.Native || got.Test != "TestNative" {
		t.Fatal(got)
	}
	fail("explore", "-run", "TestSSA", "./...")
	want := load(t, "failure.json")
	if want.Scheduling != command.Model || want.Test != "TestSSA" {
		t.Fatal(want)
	}
	for _, mode := range []string{"replay", "minimize"} {
		path := mode + ".json"
		out := fail(mode, "-out", path, "failure.json")
		if got := load(t, path); got != want {
			t.Fatal(mode, got, want)
		}
		if !strings.Contains(out, "schedtest: reusing compiled tests") {
			t.Errorf("%s rebuilt the package", mode)
		}
	}
}

// The CLI must receive the failure from the compiled child, even
// though the parent consumed the request when it started.
func TestCompiledBoundaryReplay(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	t.Setenv("ENGINE", "")
	t.Setenv("SHARED", "")
	t.Setenv("FORBID_STEPS", "")
	module(t, "boundary", map[string]string{
		"scenario_test.go": `package example

import (
	st "github.com/loov/schedtest"
	"os"
	"testing"
)

func fail(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		if a.Choose("pick", 2) == 1 {
			a.Fatal("chosen")
		}
	})
}
func shared(s *st.Scenario) {
	var x int
	s.Go("worker", func(a *st.Actor) { x++ })
	s.Invariant(func() bool { return x == 0 })
}
func TestRun(t *testing.T) {
	test := func(t *testing.T) {
		t.Run("case", func(t *testing.T) {
			o := st.Options{Trace: func([]st.Choice) {
				if os.Getenv("FORBID_STEPS") != "" {
					if err := os.WriteFile("stepped", nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}}
			if os.Getenv("SHARED") != "" {
				st.ModelConfig{Interpret: os.Getenv("ENGINE") == "interpreter", SharedMemory: true}.Check(t, shared, o)
				return
			}
			switch os.Getenv("ENGINE") {
			case "interpreter":
				st.ModelConfig{Interpret: true}.Check(t, fail, o)
			case "reference":
				st.ModelConfig{Mode: st.ModelReference}.Check(t, fail, o)
			case "compare":
				st.ModelConfig{Mode: st.ModelCompare}.Check(t, fail, o)
			default:
				st.Check(t, fail, o)
			}
		})
	}
	if os.Getenv("ENGINE") == "interpreter" {
		test(t)
		return
	}
	st.RunTest(t, test)
}
`,
	})
	if err := run([]string{"explore", ".", "--", "-tags=boundary,schedtest_compiledonly"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	want := load(t, "failure.json")
	if want.Scheduling != command.Model || want.Test != "TestRun/case" || want.Package != "example.test/boundary" || want.Schedule != "0,0.1" {
		t.Fatal(want)
	}
	for _, mode := range []string{"replay", "minimize"} {
		path := filepath.Join(t.TempDir(), mode+".json")
		if err := run([]string{mode, "-out", path, "failure.json", "--", "-tags=boundary,schedtest_compiledonly"}); exitCode(err) != 1 {
			t.Fatal(mode, err)
		}
		if got := load(t, path); got != want {
			t.Fatal(mode, got, want)
		}
	}

	for _, engine := range []string{"reference", "compare", "interpreter"} {
		t.Setenv("ENGINE", engine)
		path := filepath.Join(t.TempDir(), "replayed.json")
		if err := run([]string{"replay", "-overlay=false", "-out", path, "failure.json"}); exitCode(err) != 1 {
			t.Fatal(engine, err)
		}
		if got := load(t, path); got != want {
			t.Fatal(engine, got, want)
		}
	}
	t.Setenv("ENGINE", "")
	t.Setenv("FORBID_STEPS", "1")
	for _, kind := range []command.Scheduling{"", command.Machine, command.SharedMemory, command.Native} {
		dir := t.TempDir()
		path, out := filepath.Join(dir, "input.json"), filepath.Join(dir, "out.json")
		other := want
		other.Scheduling = kind
		if kind == "" {
			other.Version = 1
		}
		if err := other.Save(path); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"replay", "-overlay=false", "-out", out, path}); exitCode(err) != 1 {
			t.Fatal(kind, err)
		}
		for _, p := range []string{out, "stepped"} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("incompatible %q replay produced %s: %v", kind, p, err)
			}
		}
	}

	// Record a read and write in the interpreter and replay both
	// implicit steps in the compiled child.
	t.Setenv("FORBID_STEPS", "")
	t.Setenv("ENGINE", "interpreter")
	t.Setenv("SHARED", "1")
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "shared.json"), filepath.Join(dir, "replayed.json")
	if err := run([]string{"explore", "-overlay=false", "-out", src, "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	want = load(t, src)
	if want.Scheduling != command.SharedMemory || want.Schedule != "0,0,0" {
		t.Fatal(want)
	}
	t.Setenv("ENGINE", "")
	if err := run([]string{"replay", "-overlay=false", "-out", dst, src}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if got := load(t, dst); got != want {
		t.Fatal(got, want)
	}
}

func TestCompiledBenchmarkReplay(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	module(t, "benchmark", map[string]string{
		"scenario_test.go": `package example
import ("testing"; st "github.com/loov/schedtest")

func TestOther(t *testing.T) { t.Fatal("unselected test") }
func BenchmarkRun(b *testing.B) {
	st.RunBenchmark(b, func(b *testing.B) {
		b.Run("case.1", func(b *testing.B) {
			st.Check(b, func(s *st.Scenario) {
				s.Go("worker", func(a *st.Actor) { a.Fatal("broken") })
			}, st.Options{})
		})
	})
}
`,
	})
	if err := run([]string{"explore", "-overlay=false", "-run=^$", ".", "--", "-bench=BenchmarkRun"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	want := load(t, "failure.json")
	if !want.Benchmark || want.Test != "BenchmarkRun/case.1" || want.Scheduling != command.Model {
		t.Fatal(want)
	}
	for _, mode := range []string{"replay", "minimize"} {
		path := filepath.Join(t.TempDir(), mode+".json")
		if err := run([]string{mode, "-overlay=false", "-out", path, "failure.json"}); exitCode(err) != 1 {
			t.Fatal(mode, err)
		}
		if got := load(t, path); got != want {
			t.Fatal(mode, got, want)
		}
	}
}

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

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
	if err := run([]string{"explore", "-overlay=false", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	want := load(t, "failure.json")
	if want.Scheduling != command.Model || want.Test != "TestRun/case" || want.Package != "example.test/boundary" || want.Schedule != "0,0.1" {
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

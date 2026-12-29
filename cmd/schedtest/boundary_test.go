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
	// The installed command's own tags must not select tool_test.go.
	fixtureModule(t, "mixed")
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
	fail("explore", "-run", "TestCompiledSetup", "./...")
	want := load(t, "failure.json")
	if want.Scheduling != command.Model || want.Test != "TestCompiledSetup" {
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
	fixtureModule(t, "boundary")
	if err := run([]string{"explore", ".", "--", "-tags=boundary"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	want := load(t, "failure.json")
	if want.Scheduling != command.Model || want.Test != "TestRun/case" || want.Package != "example.test/boundary" || want.Schedule != "0,0.1" {
		t.Fatal(want)
	}
	for _, mode := range []string{"replay", "minimize"} {
		path := filepath.Join(t.TempDir(), mode+".json")
		if err := run([]string{mode, "-out", path, "failure.json", "--", "-tags=boundary"}); exitCode(err) != 1 {
			t.Fatal(mode, err)
		}
		if got := load(t, path); got != want {
			t.Fatal(mode, got, want)
		}
	}

	for _, engine := range []string{"reference", "compare"} {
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

	// Record a read and write using full copies and replay both
	// implicit steps in the compiled child.
	t.Setenv("FORBID_STEPS", "")
	t.Setenv("ENGINE", "reference")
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
	fixtureModule(t, "benchmark")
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

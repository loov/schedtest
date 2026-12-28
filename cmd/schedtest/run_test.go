package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/compiler"
)

func TestSameFailureDifferentSchedule(t *testing.T) {
	replay := command.Record{Test: "TestA", Package: "p", Cause: "failure", Schedule: "0,1"}
	record := replay
	record.Schedule = "0"
	if err := finish(os.Stdout, []command.Record{record}, &replay, "", nil, false); exitCode(err) != statusNotReproduced {
		t.Fatal(err)
	}
	record.Requested = replay.Schedule
	if err := finish(os.Stdout, []command.Record{record}, &replay, "", nil, false); exitCode(err) != 1 {
		t.Fatal(err)
	}
}

func TestCauseCollision(t *testing.T) {
	f := command.Record{Package: "p", Test: "TestA", Schedule: "0", Cause: "schedtest.Violation boom", OldCause: "schedtest.Violation invariant failed at boom"}
	other := f
	other.Scheduling = command.Machine
	other.Cause, other.OldCause = f.OldCause, ""
	t.Chdir(t.TempDir())
	if err := other.Report("."); err != nil {
		t.Fatal(err)
	}
	records, err := command.Reported(".")
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	if err := records[0].Save("failure.json"); err != nil {
		t.Fatal(err)
	}
	saved, err := command.Load("failure.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(os.Stdout, []command.Record{f}, &saved, "", nil, false); exitCode(err) != statusNotReproduced {
		t.Fatalf("matched a different violation: %v", err)
	}
	// A temporary report from an older test binary has no version.
	if err := other.Save("legacy.json"); err != nil {
		t.Fatal(err)
	}
	legacy, err := command.Load("legacy.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(os.Stdout, []command.Record{f}, &legacy, "", nil, false); exitCode(err) != 1 {
		t.Fatalf("legacy cause: %v", err)
	}
}

func TestReplayBenchmark(t *testing.T) {
	module(t, "bench", map[string]string{
		"bench_test.go": `package bench
import ("testing";"github.com/loov/schedtest")
func TestOther(t *testing.T){ t.Fatal("unexpected test") }
func BenchmarkX(b *testing.B){
 b.Run("case.1",func(b *testing.B){
  schedtest.Check(struct{testing.TB}{b},func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){a.Fatal("broken")})},schedtest.Options{})
 })
}`,
	})
	if err := run([]string{"explore", "-run=^$", ".", "--", "-bench=BenchmarkX"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	saved := load(t, "failure.json")
	if saved.Test != "BenchmarkX/case.1" || !saved.Benchmark {
		t.Fatal(saved)
	}
	t.Setenv("GOFLAGS", "-mod=mod -bench=Other")
	for _, mode := range []string{"replay", "minimize"} {
		if err := run([]string{mode, "-out", mode + ".json", "failure.json"}); exitCode(err) != 1 {
			t.Fatalf("%s: %v", mode, err)
		}
		if got := load(t, mode+".json"); got.Test != saved.Test {
			t.Fatal(got)
		}
		if err := run([]string{mode, "failure.json", "--", "-args", "-test.bench=Other"}); exitCode(err) != 2 {
			t.Fatalf("%s accepted a second benchmark filter: %v", mode, err)
		}
	}
}

func TestFuzzFailure(t *testing.T) {
	module(t, "fuzz", map[string]string{
		"fuzz_test.go": `package fuzz
import ("testing";"github.com/loov/schedtest")
func FuzzModel(f *testing.F){
 f.Add(1)
 f.Fuzz(func(t *testing.T,n int){
  schedtest.Check(t,func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){a.Fatal("broken")})},schedtest.Options{})
 })
}`,
	})
	if err := run([]string{"explore", ".", "--", "-fuzz=FuzzModel", "-fuzztime=1x"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if _, err := os.Stat("failure.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("saved a transient fuzz worker failure: %v", err)
	}
	if err := run([]string{"explore", "-run=FuzzModel/seed#0", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if got := load(t, "failure.json"); got.Test != "FuzzModel/seed#0" {
		t.Fatal(got)
	}
	if err := run([]string{"replay", "-out=replayed.json", "failure.json"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if got := load(t, "replayed.json"); got.Test != "FuzzModel/seed#0" {
		t.Fatal(got)
	}
}

func TestJSONOutput(t *testing.T) {
	module(t, "events", map[string]string{
		"events_test.go": `package events
import ("testing";"github.com/loov/schedtest")
func TestA(t *testing.T){
 schedtest.Check(t,func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){a.Fatal("broken")})},schedtest.Options{})
}
func TestB(t *testing.T){TestA(t)}`,
	})
	check := func(args ...string) {
		t.Helper()
		out, err := os.Create("events")
		if err != nil {
			t.Fatal(err)
		}
		stdout := os.Stdout
		os.Stdout = out
		err = run(args)
		os.Stdout = stdout
		out.Close()
		if exitCode(err) != 1 {
			t.Fatal(err)
		}
		data, err := os.ReadFile("events")
		if err != nil || len(data) == 0 {
			t.Fatal("no events", err)
		}
		for line := range bytes.Lines(data) {
			if !json.Valid(line) {
				t.Errorf("non-JSON output %q", line)
			}
		}
	}
	check("profile", ".", "--", "-json")
	t.Setenv("GOFLAGS", "-mod=mod -json")
	check("replay", "-out=again.json", "failure.json")
}

func TestProfileNames(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("check", nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, alias := os.Stat("CHECK")
	if err := os.Mkdir("other", 0700); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name     string
		conflict bool
	}{{"cpu.out", true}, {"CPU.out", alias == nil}, {"other/CPU.out", false}, {"failure.json", false}} {
		err := checkRun("profile", ".", config{cpu: "cpu.out", out: tt.name}, nil)
		if (exitCode(err) == 2) != tt.conflict {
			t.Errorf("%s: %v, want conflict %v", tt.name, err, tt.conflict)
		}
	}
}

// TestRelativeTemp checks that a subpackage can report a failure back to
// the command even when TMPDIR is relative to the command's directory.
func TestRelativeTemp(t *testing.T) {
	module(t, "temp", map[string]string{
		"sub/fail_test.go": `package sub
import ("testing";"github.com/loov/schedtest")
func TestA(t *testing.T){
 schedtest.Check(t,func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){a.Fatal("broken")})},schedtest.Options{})
}`,
	})
	t.Setenv("TMPDIR", ".")
	if err := run([]string{"explore", "-overlay=false", "./sub"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	got := load(t, "failure.json")
	if got.Package != "example.test/temp/sub" {
		t.Fatal(got)
	}
	// A failure recovered from a failed go list still names a directory.
	dir, err := filepath.Abs("sub")
	if err != nil {
		t.Fatal(err)
	}
	got.Package = dir
	if err := got.Save("recovered.json"); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"replay", "-overlay=false", "-out=again.json", "recovered.json"}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if again := load(t, "again.json"); again.Package != "example.test/temp/sub" {
		t.Fatal(again)
	}
}

func TestMissingOutputDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, c := range []config{
		{cpu: "missing/cpu.out"},
		{cpu: "cpu.out", out: "missing/failure.json"},
	} {
		if err := checkRun("profile", ".", c, nil); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

// TestFinishOutput checks that an output failure still leaves the primary
// schedule on disk and reports both errors.
func TestFinishOutput(t *testing.T) {
	t.Chdir(t.TempDir())
	read, write := io.Pipe()
	read.Close()
	defer write.Close()
	runErr := errors.New("test failed")
	f := command.Record{Test: "TestA", Schedule: "0", Cause: "x"}
	err := finish(write, []command.Record{f, {Test: "TestB"}}, &f, "saved.json", runErr, false)
	if !errors.Is(err, io.ErrClosedPipe) || !errors.Is(err, runErr) {
		t.Errorf("got %v", err)
	}
	if got := load(t, "saved.json"); got != f {
		t.Fatal(got)
	}
}

// TestFinishSaveError checks that a record that cannot be saved hides
// neither the other failures nor the result of go test.
func TestFinishSaveError(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("taken.json", nil, 0600); err != nil {
		t.Fatal(err)
	}
	f := command.Record{Package: "p", Test: "TestA", Schedule: "0", Cause: "x"}
	other := command.Record{Package: "p", Test: "TestB", Schedule: "1", Cause: "y"}
	for _, replay := range []*command.Record{nil, &f} {
		for _, result := range []error{errors.New("test failed"), errInterrupted, nil} {
			var out strings.Builder
			err := finish(&out, []command.Record{f, other}, replay, "taken.json", result, false)
			if !errors.Is(err, fs.ErrExist) || result != nil && !errors.Is(err, result) || !strings.Contains(err.Error(), `"Test": "TestA"`) || exitCode(err) != 1 {
				t.Errorf("result %v: got %v", result, err)
			}
			if !strings.Contains(out.String(), "Also failed: p TestB") || strings.Contains(out.String(), "Saved") || strings.Contains(out.String(), "Reproduced") != (replay != nil) {
				t.Errorf("result %v: printed %q", result, &out)
			}
		}
	}
}

// TestLinkerFlags compares the interpreter's selection with the value
// linked into the test. Build info keeps only the last raw -ldflags.
func TestLinkerFlags(t *testing.T) {
	const source = `package sub
import ("strings"; "testing"; "github.com/loov/schedtest")
var Version = "source"
func TestVersion(t *testing.T) {
 _, err := schedtest.Compile(func(s *schedtest.Scenario){s.Go("read",func(*schedtest.Actor){ _ = len(Version) })})
 if Version == "source" && err != nil || Version != "source" && (err == nil || !strings.Contains(err.Error(), "-ldflags=-X")) {
  t.Fatalf("linked %s, compile returned %v", Version, err)
 }
}`
	module(t, "link", map[string]string{"sub/link_test.go": source, "testdata/sub/link_test.go": source})
	if err := run([]string{"explore", "-overlay=false", "./testdata/sub", "--", "-ldflags=work=-X example.test/link/testdata/sub.Version=linked"}); err != nil {
		t.Error(err)
	}
	path, err := filepath.Abs("sub")
	if err != nil {
		t.Fatal(err)
	}
	const set = "-X example.test/link/sub.Version=linked"
	for _, args := range [][]string{
		{"-ldflags=" + set, "-ldflags=unmatched/pkg=-s"},
		{"-ldflags=-pluginpath -X " + set},
		{"-ldflags=" + set, "-ldflags=" + path + "=-s"},
		{"-ldflags=" + path + "=" + set},
		{"-ldflags=example.test/link/...=" + set, "-ldflags=./other=-s"},
		{"-ldflags=unmatched/pkg=" + set},
		{"-ldflags=work=" + set},
		{"-ldflags=tool=" + set},
		{"-ldflags=./sub=" + set, "-ldflags=./...=-s"},
		{"-trimpath", "-ldflags", "./sub=" + set},
	} {
		if err := run(append([]string{"explore", "-overlay=false", "./sub", "--"}, args...)); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("go.mod", append(mod, "\ntool example.test/link/sub\n"...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"explore", "-overlay=false", "./sub", "--", "-ldflags=tool=" + set}); err != nil {
		t.Error(err)
	}
	t.Setenv("GOFLAGS", "-mod=mod '-ldflags="+set+"'")
	if err := run([]string{"explore", "-overlay=false", "./sub", "--", "-ldflags=other=-s"}); err != nil {
		t.Error(err)
	}
}

func TestMaskedFailure(t *testing.T) {
	module(t, "masked", map[string]string{"boom_test.go": `package masked
import("testing";"os";st "github.com/loov/schedtest")
func TestMain(m *testing.M){m.Run(); os.Exit(0)}
func TestBoom(t *testing.T){st.Test(t,func(s *st.Scenario){s.Go("boom",func(a *st.Actor){a.Fatal("boom")})},st.Options{})}
`})
	for _, args := range [][]string{{"explore", "-out", "x.json", "."}, {"replay", "x.json"}, {"minimize", "-out", "y.json", "x.json"}} {
		e := run(args)
		if exitCode(e) != 1 {
			t.Errorf("%v: got %v, want status 1", args, e)
		}
	}
}

// A closed stdout can kill the process as soon as the summary fills
// the buffer. Unlike an io.Pipe error, SIGPIPE need not return to finish.
func TestFinishClosedStdout(t *testing.T) {
	f := command.Record{Test: "TestFirst", Schedule: "0", Cause: "first"}
	if path := os.Getenv("SCHEDTEST_PIPE_RECORD"); path != "" {
		other := command.Record{Test: "TestOther", Schedule: strings.Repeat("0,", 3000) + "0"}
		_ = finish(os.Stdout, []command.Record{f, other}, nil, path, nil, false)
		return
	}
	path := filepath.Join(t.TempDir(), "saved.json")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestFinishClosedStdout$")
	cmd.Env = append(os.Environ(), "SCHEDTEST_PIPE_RECORD="+path)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	cmd.Stdout = w
	// Either exit status is possible depending on the host's SIGPIPE handling.
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	if got := load(t, path); got != f {
		t.Fatal(got)
	}
}

// A saved schedule can exceed the kernel's limit on a single argument.
// Check the flag in the child so both modes have to transfer every step.
func TestLongReplay(t *testing.T) {
	module(t, "long", map[string]string{
		"long_test.go": `package long
import ("flag"; "os"; "testing"; _ "github.com/loov/schedtest")
func TestLong(t *testing.T) {
	s := flag.Lookup("schedtest.replay").Value.String()
	if err := os.WriteFile("received", []byte(s), 0600); err != nil { t.Fatal(err) }
}`,
	})
	record := command.Record{Package: "example.test/long", Test: "TestLong", Schedule: strings.Repeat("0,", 69999) + "1", Cause: "failure"}
	if err := record.Save("saved.json"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"replay", "minimize"} {
		if err := run([]string{mode, "saved.json"}); exitCode(err) != statusNotReproduced {
			t.Fatalf("%s: %v", mode, err)
		}
		got, err := os.ReadFile("received")
		if err != nil || string(got) != record.Schedule {
			t.Fatalf("%s received %d bytes: %v", mode, len(got), err)
		}
		if err := os.Remove("received"); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{mode, "saved.json", "--", "-schedtest.replay-file=other.json"}); exitCode(err) != 2 {
			t.Errorf("%s accepted a second schedule: %v", mode, err)
		}
	}
}

// TestOutdatedPlans checks that a run on plans under another name tells
// when their source has changed since.
func TestOutdatedPlans(t *testing.T) {
	const source = `package plans
import ("testing";"github.com/loov/schedtest")
//schedtest:scenario
func Hits(s *schedtest.Scenario){
 var hits, served int
 s.Group("h",2,func(a *schedtest.Actor){hits++;served++})
 s.Invariant(func()bool{return hits==served})
}
func TestHits(t *testing.T){schedtest.Check(t,Hits,schedtest.Options{})}`
	module(t, "plans", map[string]string{"hits_test.go": source})
	if err := (compiler.Options{Tests: true}).Generate(".", "plans_test.go"); err != nil {
		t.Fatal(err)
	}
	explore := func() string {
		t.Helper()
		log, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
		if err != nil {
			t.Fatal(err)
		}
		defer log.Close()
		stderr := os.Stderr
		os.Stderr = log
		defer func() { os.Stderr = stderr }()
		if err := run([]string{"explore", "."}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(log.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if out := explore(); !strings.Contains(out, "plans_test.go") || strings.Contains(out, "out of date") {
		t.Error("current plans:", out)
	}
	raced := strings.Replace(source, "hits++;served++", `seen:=hits;a.Step("read");hits=seen+1;served++`, 1)
	if err := os.WriteFile("hits_test.go", []byte(raced), 0600); err != nil {
		t.Fatal(err)
	}
	if out := explore(); !strings.Contains(out, "plans_test.go is out of date") {
		t.Error("changed source:", out)
	}
}

// A saved replay must distinguish panic payloads with the same text.
// Include two packages whose types have the same abbreviated spelling.
func TestReplayPanicType(t *testing.T) {
	module(t, "payload", map[string]string{
		"a/item.go": "package item; type Code int",
		"b/item.go": "package item; type Code int",
		"panic_test.go": `package payload
import("os";"testing"; "github.com/loov/schedtest"; a "example.test/payload/a"; b "example.test/payload/b")
func TestBoom(t *testing.T) {
 schedtest.Test(t, func(s *schedtest.Scenario) {
  s.Go("boom", func(*schedtest.Actor) {
   switch os.Getenv("PAYLOAD") {
   case "a": panic([]a.Code{1})
   case "b": panic([]b.Code{1})
   case "text": panic("1")
   default: panic(1)
   }
  })
 }, schedtest.Options{})
}`,
	})
	for _, pair := range [][2]string{{"number", "text"}, {"a", "b"}} {
		path := pair[0] + ".json"
		t.Setenv("PAYLOAD", pair[0])
		if err := run([]string{"explore", "-out", path, "."}); exitCode(err) != 1 {
			t.Fatal("expected panic", err)
		}
		if err := run([]string{"replay", path}); exitCode(err) != 1 {
			t.Fatal("original panic did not reproduce", err)
		}
		t.Setenv("PAYLOAD", pair[1])
		for _, mode := range []string{"replay", "minimize"} {
			if err := run([]string{mode, "-out=", path}); exitCode(err) != statusNotReproduced {
				t.Errorf("%s matched %s and %s: %v", mode, pair[0], pair[1], err)
			}
		}
	}
}

func TestLegacyPanicType(t *testing.T) {
	f := command.Record{Version: 1, Test: "Test", Cause: "panic: 1", Schedule: "0", PanicType: "int"}
	legacy := f
	legacy.PanicType = ""
	if !reproduces(f, legacy) || reproduces(legacy, f) {
		t.Fatal("only a saved record without a panic type can match by text alone")
	}
	legacy.Version = 0
	if !reproduces(f, legacy) {
		t.Fatal("unversioned record did not match")
	}
}

// Both go test and the test binary create output files before the
// runner has a chance to save the failure record.
func TestGoOutputCollisions(t *testing.T) {
	module(t, "outputs", map[string]string{
		"sub/outputs.go": "package sub; func Sample(){}",
		"sub/outputs_test.go": `package sub
import ("testing";_ "github.com/loov/schedtest")
func TestPass(t *testing.T) {}`,
	})
	record := command.Record{Package: "example.test/outputs/sub", Test: "TestPass", Schedule: "0", Cause: "boom"}
	if err := record.Save("saved.json"); err != nil {
		t.Fatal(err)
	}
	for i, args := range [][]string{
		{"replay", "saved.json", "--", "-coverprofile=saved.json"},
		{"minimize", "saved.json", "--", "-trace", "./saved.json"},
		{"replay", "saved.json", "--", "-outputdir", "sub", "-trace=../saved.json"},
		{"replay", "saved.json", "--", "-args", "-test.memprofile=../saved.json"},
		{"replay", "saved.json", "--", "-args", "-test.memprofile=../saved.json", "-custom", "x", "-test.memprofile=other"},
		{"explore", "./sub", "--", "-blockprofile=failure.json"},
		{"explore", "./sub", "--", "-args", "-test.testlogfile=../failure.json"},
		{"replay", "saved.json", "--", "-cover", "-args", "-test.coverprofile=../saved.json"},
		{"replay", "saved.json", "--", "-cpuprofile=saved.json"},
		{"profile", "./sub", "--", "-mutexprofile=cpu.out"},
		{"explore", "-out=suite.test", "./sub", "--", "-o=suite.test"},
		{"explore", "-out=sub/mem", "./sub", "--", "-memprofile=mem", "-outputdir=sub"},
		{"replay", "saved.json", "--", "-coverprofile=saved.json", "-args", "-test.outputdir=sub"},
	} {
		if err := run(args); exitCode(err) != 2 {
			t.Errorf("%d: %q: want refusal, got %v", i, args, err)
		}
		if r, err := command.Load("saved.json"); err != nil || r != record {
			t.Fatalf("replay input overwritten: %+v, %v", r, err)
		}
	}
	if os.Link("saved.json", "alias") == nil {
		if err := run([]string{"replay", "saved.json", "--", "-coverprofile=alias"}); exitCode(err) != 2 {
			t.Fatalf("alias of replay file: %v", err)
		}
	}
	t.Setenv("GOFLAGS", "-mod=mod -outputdir=sub -coverprofile=../saved.json")
	if err := run([]string{"replay", "saved.json"}); exitCode(err) != 2 {
		t.Fatalf("GOFLAGS collision: %v", err)
	}
	if err := run([]string{"replay", "saved.json", "--", "-coverprofile=saved.json"}); exitCode(err) != statusNotReproduced {
		t.Fatalf("explicit override: %v", err)
	}
	if _, err := os.Stat("sub/saved.json"); err != nil {
		t.Fatal(err)
	}
	if r, err := command.Load("saved.json"); err != nil || r != record {
		t.Fatalf("replay input overwritten: %+v, %v", r, err)
	}
}

func TestGoBinaryCollisions(t *testing.T) {
	module(t, "binary", map[string]string{
		"sub/v2/test_test.go": `package other
import ("testing";_ "github.com/loov/schedtest")
func TestPass(t *testing.T) {}`,
	})
	binary := "sub.test"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	for _, args := range [][]string{
		{"explore", "-out=" + binary, "./sub/v2", "--", "-memprofile=mem.pprof"},
		{"explore", "-out=sub/" + binary, "./sub/v2", "--", "-o=sub"},
	} {
		if err := run(args); exitCode(err) != 2 {
			t.Errorf("%q: want refusal, got %v", args, err)
		}
	}
	// A trace alone does not leave a test binary behind.
	if err := run([]string{"explore", "-out=" + binary, "./sub/v2", "--", "-trace=trace.out"}); err != nil {
		t.Fatal(err)
	}
}

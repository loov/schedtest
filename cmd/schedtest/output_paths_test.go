package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/gosource"
)

func outputModule(t *testing.T) {
	t.Helper()
	module(t, "paths", map[string]string{"sub/pass_test.go": `package sub
import ("testing";"flag";_ "github.com/loov/schedtest")
var _ = flag.String("note","","")
var _ = flag.Bool("quiet",false,"")
func TestPass(t *testing.T) {}`})
}

func checkTraceInput(t *testing.T, file string, flags ...string) {
	t.Helper()
	r := command.Record{Scheduling: command.Native, Package: "example.test/paths/sub", Test: "TestPass", Schedule: "0", Cause: "boom"}
	if err := r.Save(file); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(append([]string{"replay", file, "--"}, flags...)); exitCode(err) != 2 {
		t.Errorf("expected collision refusal for %q, got %v", flags, err)
	}
	if after, err := os.ReadFile(file); err != nil || !bytes.Equal(before, after) {
		t.Errorf("replay input changed: %v", err)
	}
}

func TestTraceOutputDir(t *testing.T) {
	outputModule(t)
	checkTraceInput(t, "sub/saved.json", "-trace=saved.json", "-quiet", "value", "-outputdir=.")
	checkTraceInput(t, "empty.json", "-outputdir=", "-trace=../empty.json")
	checkTraceInput(t, "custom.json", "-args", "-note", "-test.outputdir=sub", "-test.trace=../custom.json")
	checkTraceInput(t, "bool.json", "-args", "-quiet", "-test.outputdir=..", "-test.trace=bool.json")
	checkTraceInput(t, "driver.json", "-note", "-outputdir=sub", "-trace=../driver.json")
	t.Setenv("GOFLAGS", "-mod=mod -outputdir=")
	checkTraceInput(t, "env.json", "-trace=../env.json")
	// An explicit override and an unambiguous custom flag are safe.
	if err := run([]string{"explore", "-out=out.trace", "./sub", "--", "-outputdir=sub", "-trace=out.trace", "-args", "-note=x", "-test.outputdir=."}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("sub/out.trace"); err != nil {
		t.Fatal(err)
	}
}

func TestTraceLinks(t *testing.T) {
	outputModule(t)
	if err := os.Mkdir("sub/nested", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.FromSlash("sub/nested"), "alias"); err != nil {
		t.Skip(err)
	}
	if runtime.GOOS != "windows" { // Windows resolves .. before following directory links.
		checkTraceInput(t, "sub/saved.json", "-trace=alias/../saved.json")
		checkTraceInput(t, "sub/binary.json", "-args", "-test.outputdir=../alias", "-test.trace=../binary.json")
	}
	absolute, err := filepath.Abs("planned.json")
	if err != nil {
		t.Fatal(err)
	}
	links := []struct{ link, target string }{
		{"trace.link", "planned.json"},
		{"indirect", "trace.link"},
		{"sub/link", "../planned.json"},
		{"absolute", absolute},
	}
	for _, tt := range links {
		if err := os.Symlink(filepath.FromSlash(tt.target), tt.link); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"explore", "-out=planned.json", "./sub", "--", "-trace=" + tt.link}); exitCode(err) != 2 {
			t.Errorf("%s: expected refusal, got %v", tt.link, err)
		}
		if _, err := os.Stat("planned.json"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("report path was used: %v", err)
		}
	}
	if err := os.Symlink("loop", "loop"); err != nil {
		t.Fatal(err)
	}
	if _, err := sameOutput("loop", "planned.json"); err == nil {
		t.Error("accepted a symlink loop")
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.Symlink("alias/../../planned.json", "outside"); err != nil {
		t.Fatal(err)
	}
	if same, err := sameOutput("outside", "planned.json"); err != nil || !same {
		t.Errorf("link through parent: %v, %v", same, err)
	}
	// The same basename under a different parent must still work.
	if err := run([]string{"explore", "-out=other.trace", "./sub", "--", "-trace=alias/../other.trace"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("sub/other.trace"); err != nil {
		t.Fatal(err)
	}
}

func TestArtifactDirectory(t *testing.T) {
	outputModule(t)
	for _, tc := range []struct {
		out   string
		flags []string
	}{
		{"_artifacts", []string{"-artifacts"}},
		{"sub/_artifacts", []string{"-outputdir=sub", "-test.artifacts"}},
		{"sub/_artifacts", []string{"-args", "-test.artifacts"}},
		{"_artifacts", []string{"-args", "-test.outputdir=..", "-test.artifacts"}},
	} {
		c := config{out: tc.out, goTest: tc.flags}
		if err := checkGoOutputs(gosource.Build{}, "explore", "./sub", c, nil); exitCode(err) != 2 {
			t.Errorf("%s %q: %v", tc.out, tc.flags, err)
		}
	}
}

func TestCoverageOutputDir(t *testing.T) {
	outputModule(t)
	checkTraceInput(t, "sub/saved.json", "-cover", "-outputdir=.", "-args", "-test.coverprofile=saved.json")
	checkTraceInput(t, "sub/second.json", "-cover", "-coverprofile=second.json", "-quiet", "value", "-coverprofile=")
}

// An override after -- reaches go test but not the go list run in the
// test package directory to resolve the recorded import path.
func TestInheritedGoDebugOutput(t *testing.T) {
	module(t, "paths", map[string]string{"sub/fail_test.go": `package sub
import ("testing";"github.com/loov/schedtest/native")
func TestPass(t *testing.T) {
 native.Check(t, func(s *native.Scenario){
  s.Go("actor", func(a *native.Actor){a.Fatal("boom")})
 }, native.Options{})
}`})
	for _, name := range []string{"debug-runtime-trace", "debug-actiongraph", "debug-trace"} {
		t.Run(name, func(t *testing.T) {
			file := name + ".json"
			c := config{input: "sub/" + file, goTest: []string{"-" + name + "=" + file}}
			if err := checkGoOutputs(gosource.Build{}, "replay", "./sub", c, nil); err != nil {
				t.Fatalf("explicit flag: %v", err)
			}
			t.Setenv("GOFLAGS", "-mod=mod -"+name+"="+file)
			checkTraceInput(t, "sub/"+file, "-"+name+"=elsewhere")
		})
	}
}

// go test joins a relative binary target to the working directory. It
// checks for a directory before that join, and leaves absolute files alone.
func TestBinaryParentLink(t *testing.T) {
	outputModule(t)
	if err := os.Mkdir("sub/nested", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.FromSlash("sub/nested"), "alias"); err != nil {
		t.Skip(err)
	}
	const path = "alias/../saved.json"
	checkTraceInput(t, "saved.json", "-o="+path)
	t.Setenv("GOFLAGS", "-mod=mod -o=alias/../failure.json")
	if err := run([]string{"explore", "./sub"}); exitCode(err) != 2 {
		t.Fatalf("binary collision via GOFLAGS: %v", err)
	}
	if _, err := os.Stat("failure.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("binary used the report path", err)
	}
	if runtime.GOOS != "windows" {
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		c := config{input: "sub/saved.json", goTest: []string{"-o=" + path}}
		if err := checkGoOutputs(gosource.Build{}, "replay", "./sub", c, nil); err != nil {
			t.Fatal("relative target:", err)
		}
		c.goTest = []string{"-o=" + dir + "/" + path}
		if err := checkGoOutputs(gosource.Build{}, "replay", "./sub", c, nil); exitCode(err) != 2 {
			t.Fatal("absolute target:", err)
		}
	}
}

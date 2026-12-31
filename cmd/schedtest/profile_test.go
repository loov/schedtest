package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestProfileCollision(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := checkRun("profile", ".", config{out: "./profile", cpu: "profile"}, nil); exitCode(err) != 2 {
		t.Fatal(err)
	}
}

func TestProfileFailure(t *testing.T) {
	module(t, "exit", map[string]string{
		"exit_test.go": `package exit
import ("os";"testing")
func TestAbrupt(t *testing.T){os.Exit(1)}
func TestFailure(t *testing.T){t.Fatal("failed")}`,
	})
	if err := run([]string{"profile", "-run=TestAbrupt", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if _, err := os.Stat("cpu.out"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published incomplete profile: %v", err)
	}
	if err := run([]string{"profile", "-run=TestFailure", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if info, err := os.Stat("cpu.out"); err != nil || info.Size() == 0 {
		t.Fatal(info, err)
	}
}

// A single profile must contain work from the host, a compiled test
// and a compiled benchmark. Each runs in a different process.
func TestCompiledProfile(t *testing.T) {
	module(t, "cpus", map[string]string{
		"cpu_test.go": `package cpus
import ("os";"testing";"time"; "github.com/loov/schedtest")

func busy() {
 start:=time.Now()
 for time.Since(start)<200*time.Millisecond {}
}
func TestHost(t *testing.T) {busy()}
func TestChild(t *testing.T) {schedtest.Run(t, measuredTest)}
func measuredTest(t *testing.T) {busy()}
func BenchmarkChild(b *testing.B) {schedtest.RunBenchmark(b, measuredBenchmark)}
func measuredBenchmark(b *testing.B) {busy()}
func TestAbrupt(t *testing.T) {schedtest.Run(t,func(t *testing.T){os.Exit(1)})}
`,
	})
	if err := run([]string{"profile", "-run=^Test(Host|Child)$", ".", "--", "-bench=^BenchmarkChild$", "-benchtime=1x", "-outputdir=" + t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), "go", "tool", "pprof", "-raw", "cpu.out").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range []string{"TestHost", "measuredTest", "measuredBenchmark"} {
		if !strings.Contains(string(out), "example.test/cpus."+name+" ") {
			t.Errorf("missing %s in profile\n%s", name, out)
		}
	}
	if err := run([]string{"profile", "-run=TestAbrupt", "-cpu=broken.cpu", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if _, err := os.Stat("broken.cpu"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published incomplete child profile: %v", err)
	}
}

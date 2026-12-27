package schedtest

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/proctree"
)

// RunTest runs body in a copy of the package test binary built with
// compiled scenarios. Call it once from a top-level test and put all
// setup, subtests and cleanup inside body. Package initialization and
// code outside body run again in the child.
//
// This experimental boundary supports Check on local scenarios. An
// unsupported scenario fails the test without using the interpreter.
func RunTest(t *testing.T, body func(*testing.T)) {
	t.Helper()
	if strings.Contains(t.Name(), "/") {
		t.Fatal("schedtest: call RunTest at the top level and put subtests inside it")
	}
	if compiledCheck != nil {
		runBody(t, body)
		return
	}
	if os.Getenv(boundaryResult) != "" {
		t.Fatal("schedtest: child has no compiled runner")
	}
	if _, loaded := boundaries.LoadOrStore(t, true); loaded {
		t.Fatal("schedtest: use one RunTest per test")
	}
	t.Cleanup(func() { boundaries.Delete(t) })
	dir := t.TempDir()
	binary, err := boundaryBinary(t, dir)
	if err != nil {
		t.Fatal("schedtest: compiling test package:", err)
	}
	result := filepath.Join(dir, "result")
	args := []string{"-test.run=^" + regexp.QuoteMeta(t.Name()) + "$"}
	if testing.Short() {
		args = append(args, "-test.short")
	}
	if testing.Verbose() {
		args = append(args, "-test.v")
	}
	if deadline, ok := t.Deadline(); ok {
		args = append(args, "-test.timeout="+time.Until(deadline).String())
	}
	if skip := flag.Lookup("test.skip"); skip != nil && skip.Value.String() != "" {
		args = append(args, "-test.skip="+skip.Value.String())
	}
	cmd := exec.CommandContext(t.Context(), binary, args...)
	cmd.Dir = startDir
	cmd.Env = append(cmd.Environ(), boundaryResult+"="+result)
	cmd.WaitDelay = time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = proctree.Run(cmd)
	state, readErr := os.ReadFile(result)
	if err != nil || readErr != nil || string(state) != "pass" && string(state) != "skip" {
		t.Fatalf("schedtest: compiled test %s failed (%v, result %q)\n%s", t.Name(), err, state, &out)
	}
	if string(state) == "skip" {
		t.Skip(out.String())
	}
	if testing.Verbose() {
		t.Log(out.String())
	}
}

const boundaryResult = "SCHEDTEST_SSA_RESULT"

var (
	boundaries      sync.Map
	compiledCheck   func(testing.TB, func(*Scenario), Options) Stats
	compiledPackage struct {
		sync.Once
		code []byte
		err  error
	}
)

func boundaryBinary(t *testing.T, dir string) (string, error) {
	t.Helper()
	bin := filepath.Join(dir, "compiled.test")
	first := false
	compiledPackage.Do(func() {
		t.Log("schedtest: building compiled tests")
		first = true
		compiledPackage.code, compiledPackage.err = buildBoundary(t.Context(), dir)
	})
	if compiledPackage.err != nil {
		return "", compiledPackage.err
	}
	if !first {
		if err := os.WriteFile(bin, compiledPackage.code, 0700); err != nil {
			return "", err
		}
	}
	return bin, nil
}

// A zero exit status alone is insufficient. TestMain can suppress
// failures, and testing also succeeds when the filter selects no test.
func runBody(t *testing.T, body func(*testing.T)) {
	t.Helper()
	path := os.Getenv(boundaryResult)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("schedtest: cannot start compiled test:", err)
	}
	t.Cleanup(func() {
		state := "pass"
		if t.Failed() {
			state = "fail"
		} else if t.Skipped() {
			state = "skip"
		}
		if _, err := fmt.Fprint(f, state); err != nil {
			t.Error(err)
		}
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	body(t)
}

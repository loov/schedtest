//go:build unix

package main

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestSecondSignal checks that a second signal ends the wait for a process
// that ignores the interrupt, that the command still saves and prints the
// failures, and that repeats of one request do not count as a second one.
func TestSecondSignal(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGHUP} {
		if signal.Ignored(sig) {
			t.Skip("the command inherits an ignored signal")
		}
	}
	bin := filepath.Join(t.TempDir(), "schedtest")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	module(t, "second", map[string]string{
		"second_test.go": `package second
import "github.com/loov/schedtest/native"
import ("os";"os/exec";"os/signal";"testing";"time";"github.com/loov/schedtest")
func fail(t *testing.T){native.Check(t,func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){panic("broken")})},schedtest.Options{})}
func TestA(t *testing.T){fail(t)}
func TestB(t *testing.T){fail(t)}
func TestHangs(t *testing.T){
 if os.Getenv("STUBBORN")!="" { signal.Ignore(os.Interrupt) } else { signal.Reset(os.Interrupt) }
 if err:=exec.Command("sh","-c",os.Getenv("HELPER")).Start();err!=nil{t.Fatal(err)}
 time.Sleep(time.Minute)
}`,
	})
	const (
		ready    = `echo $$ >"$DIR/tmp"; mv "$DIR/tmp" "$DIR/pid"; `
		stubborn = `trap "" INT; ` + ready + `while :; do sleep 0.05; done`
		cleanup  = `trap 'sleep 1; echo >"$DIR/cleaned"; exit' INT; ` + ready + `while :; do sleep 0.05; done`
	)
	const second = 500 * time.Millisecond // more than sameRequest
	type step struct {
		after time.Duration
		sig   syscall.Signal
	}
	for _, tt := range []struct {
		name     string
		stubborn bool // the test binary ignores the interrupt too
		helper   string
		signals  []step
		cleaned  bool
	}{
		{"interrupt twice", false, stubborn, []step{{0, syscall.SIGINT}, {second, syscall.SIGINT}}, false},
		{"go test still runs", true, stubborn, []step{{0, syscall.SIGINT}, {second, syscall.SIGTERM}}, false},
		// The third arrives while the command saves the failures.
		{"three", false, stubborn, []step{{0, syscall.SIGTERM}, {second, syscall.SIGINT}, {20 * time.Millisecond, syscall.SIGINT}}, false},
		// timeout signals the command and then its whole group. A wrapper
		// can pass on the interrupt that the terminal sent to both.
		{"repeated request", false, cleanup, []step{{0, syscall.SIGTERM}, {5 * time.Millisecond, syscall.SIGTERM}, {5 * time.Millisecond, syscall.SIGINT}}, true},
		{"hangup later", false, cleanup, []step{{0, syscall.SIGINT}, {second, syscall.SIGHUP}, {0, syscall.SIGHUP}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			failure := filepath.Join(dir, "failure.json")
			cmd := exec.CommandContext(t.Context(), bin, "explore", "-out", failure, ".")
			cmd.WaitDelay = time.Second // a leaked helper can inherit the pipes
			cmd.Env = append(os.Environ(), "TMPDIR="+dir, "DIR="+dir, "HELPER="+tt.helper)
			if tt.stubborn {
				cmd.Env = append(cmd.Env, "STUBBORN=1")
			}
			var out strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			helper := 0
			wait := func() error {
				t.Helper()
				select {
				case err := <-done:
					return err
				case <-time.After(7 * time.Second):
					cmd.Process.Kill()
					if helper > 0 {
						syscall.Kill(helper, syscall.SIGKILL)
					}
					t.Fatal("command did not exit within seven seconds")
					return nil
				}
			}
			for deadline := time.Now().Add(time.Minute); helper == 0; time.Sleep(10 * time.Millisecond) {
				if data, err := os.ReadFile(filepath.Join(dir, "pid")); err == nil {
					helper, _ = strconv.Atoi(strings.TrimSpace(string(data)))
				}
				if time.Now().After(deadline) {
					cmd.Process.Signal(syscall.SIGTERM)
					t.Fatalf("the test did not start: %v\n%s", wait(), &out)
				}
			}
			for _, s := range tt.signals {
				time.Sleep(s.after)
				cmd.Process.Signal(s.sig)
			}
			err := wait()
			if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 1 || !strings.HasSuffix(out.String(), "interrupted\n") {
				t.Errorf("%v\n%s", err, &out)
			}
			if !strings.Contains(out.String(), "Also failed: example.test/second TestB -schedtest.replay=") || !strings.Contains(out.String(), "Saved "+failure) {
				t.Errorf("did not print the failures:\n%s", &out)
			}
			if got := load(t, failure); got.Test != "TestA" {
				t.Errorf("saved %+v", got)
			}
			if _, err := os.Stat(filepath.Join(dir, "cleaned")); (err == nil) != tt.cleaned {
				t.Errorf("cleanup: %v, want %v", err, tt.cleaned)
			}
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(helper)).Output()
				if err != nil || strings.HasPrefix(strings.TrimSpace(string(state)), "Z") {
					break
				}
				if time.Now().After(deadline) {
					syscall.Kill(helper, syscall.SIGKILL)
					t.Fatalf("left process %d running in state %s", helper, state)
				}
			}
		})
	}
}

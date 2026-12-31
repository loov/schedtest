//go:build unix

package main

import (
	"cmp"
	"context"
	"errors"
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

// TestSignal stops a run after one test has failed and another hangs. The
// command must save the recorded failure, remove its temporary directory
// and stop the test binary, also when only the command gets the signal. A
// terminal and its shell can both send a hangup, so that one repeats.
func TestSignal(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "schedtest")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	module(t, "hang", map[string]string{
		"hang_test.go": `package hang
import "github.com/loov/schedtest/native"
import ("os";"strconv";"testing";"time";"github.com/loov/schedtest")
func TestFails(t *testing.T){native.Check(t,func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){panic("broken")})},schedtest.Options{})}
func TestHangs(t *testing.T){
 if os.Getenv("COMPILED")=="yes"{schedtest.Run(t,hang)}else{hang(t)}
}
func hang(t *testing.T){
 if err:=os.WriteFile("pid.tmp",[]byte(strconv.Itoa(os.Getpid())),0600);err!=nil{t.Fatal(err)}
 if err:=os.Rename("pid.tmp","pid");err!=nil{t.Fatal(err)}
 time.Sleep(time.Minute)
}`,
	})
	alive := func(pid int) bool { return syscall.Kill(pid, 0) == nil }
	for _, tt := range []struct {
		name   string
		mode   string
		sig    syscall.Signal
		script string // starts the command as $0
		before func(t *testing.T, command, test int)
	}{
		{name: "early-return"},
		{name: "terminated", sig: syscall.SIGTERM},
		{name: "compiled", sig: syscall.SIGINT},
		{name: "interrupt", mode: "profile", sig: syscall.SIGINT},
		{name: "hangup", sig: syscall.SIGHUP},
		{name: "nohup", sig: syscall.SIGTERM, script: `trap "" HUP; exec "$0" "$@"`, before: func(t *testing.T, command, test int) {
			syscall.Kill(command, syscall.SIGHUP)
			time.Sleep(200 * time.Millisecond)
			if !alive(test) {
				t.Error("an ignored hangup stopped the test binary")
			}
		}},
		{name: "suspend", sig: syscall.SIGTERM, before: func(t *testing.T, command, test int) {
			wait := func(pid int, stopped bool) {
				t.Helper()
				for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
					state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
					if err == nil && strings.HasPrefix(string(state), "T") == stopped {
						return
					}
					if time.Now().After(deadline) {
						t.Errorf("process %d is in state %q, want stopped=%v: %v", pid, state, stopped, err)
						return
					}
				}
			}
			syscall.Kill(command, syscall.SIGTSTP)
			wait(test, true)
			wait(command, true)
			syscall.Kill(command, syscall.SIGCONT)
			wait(command, false)
			wait(test, false)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.sig == syscall.SIGHUP && signal.Ignored(tt.sig) {
				t.Skip("the command inherits the ignored signal")
			}
			os.Remove("pid")
			os.Remove("failure.json")
			tmp := t.TempDir()
			mode := cmp.Or(tt.mode, "explore")
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, mode, ".")
			if tt.script != "" {
				cmd = exec.CommandContext(ctx, "sh", "-c", tt.script, bin, mode, ".")
			}
			// Give schedtest time to stop its separate test group before
			// exec forces it to exit, even if the command is suspended.
			cmd.Cancel = func() error {
				err := cmd.Process.Signal(syscall.SIGTERM)
				cmd.Process.Signal(syscall.SIGCONT)
				return err
			}
			cmd.WaitDelay = 15 * time.Second
			cmd.Env = append(os.Environ(), "TMPDIR="+tmp)
			if tt.name == "compiled" {
				cmd.Env = append(cmd.Env, "COMPILED=yes", "SCHEDTEST_SSA_CACHE=off")
			}
			var out strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				done <- cmd.Wait()
				close(done)
			}()
			var pid int
			defer func() {
				cancel()
				<-done
				if pid > 0 && alive(pid) {
					syscall.Kill(pid, syscall.SIGKILL)
					t.Error("left the test binary running")
				}
			}()
			for deadline := time.Now().Add(time.Minute); pid == 0; time.Sleep(10 * time.Millisecond) {
				if data, err := os.ReadFile("pid"); err == nil {
					pid, _ = strconv.Atoi(string(data))
				}
				select {
				case err := <-done:
					t.Fatalf("exited before the test started: %v\n%s", err, &out)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("the test did not start")
				}
			}
			if tt.sig == 0 {
				return // exercise cleanup while the test is still running
			}
			if tt.before != nil {
				tt.before(t, cmd.Process.Pid, pid)
			}
			cmd.Process.Signal(tt.sig)
			if tt.sig == syscall.SIGHUP {
				done := make(chan bool)
				defer close(done)
				go func() {
					for cmd.Process.Signal(tt.sig) == nil {
						select {
						case <-done:
							return
						case <-time.After(time.Millisecond):
						}
					}
				}()
			}
			err := <-done
			if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 1 || !strings.HasSuffix(out.String(), "interrupted\n") {
				t.Errorf("%v\n%s", err, &out)
			}
			if got := load(t, "failure.json"); got.Test != "TestFails" || got.Package != "example.test/hang" {
				t.Errorf("saved %+v", got)
			}
			if left, _ := filepath.Glob(filepath.Join(tmp, "schedtest-*")); len(left) > 0 {
				t.Error("left", left)
			}
			if _, err := os.Stat("cpu.out"); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("published an interrupted profile: %v", err)
			}
		})
	}
}

// TestEarlySignal interrupts the command while it asks go for GOFLAGS,
// before the tests start.
func TestEarlySignal(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\nkill -INT $PPID\nexec sleep 20\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("GOFLAGS", "-tags=early")
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	if err := run([]string{"explore", "."}); err != errInterrupted {
		t.Fatal("got", err)
	}
}

type cancelProfile struct {
	strings.Builder
	cancel context.CancelFunc
}

func (w *cancelProfile) Write(p []byte) (int, error) {
	n, err := w.Builder.Write(p)
	if strings.Contains(w.String(), "ready") {
		w.cancel()
	}
	return n, err
}

// Stopping the go command must also interrupt its pprof subprocess.
func TestCancelProfile(t *testing.T) {
	if signal.Ignored(os.Interrupt) {
		t.Skip("interrupt ignored")
	}
	bin := t.TempDir()
	const script = `#!/bin/sh
sh -c 'trap "echo stopped; exit 0" INT; echo ready; sleep 2'
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	output := &cancelProfile{cancel: cancel}
	if err := summarize(ctx, nil, output, "", ""); err == nil || !strings.Contains(output.String(), "stopped") {
		t.Fatal(err, output.String())
	}
}

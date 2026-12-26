//go:build unix

package proctree

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// suspender cancels the context of a command when it prints ready and
// suspends this process when it prints cleaning.
type suspender struct {
	strings.Builder
	cancel    context.CancelFunc
	suspended bool
}

func (s *suspender) Write(b []byte) (int, error) {
	n, err := s.Builder.Write(b)
	if strings.Contains(s.String(), "ready") {
		s.cancel()
	}
	if !s.suspended && strings.Contains(s.String(), "cleaning") {
		s.suspended = true
		syscall.Kill(os.Getpid(), syscall.SIGTSTP)
	}
	return n, err
}

// TestSuspendedGrace checks that the time for which this process is
// suspended does not count toward cmd.WaitDelay, neither for the command
// nor for a process that outlives it.
func TestSuspendedGrace(t *testing.T) {
	const delay = 2 * time.Second
	if script := os.Getenv("PROCTREE_GRACE"); script != "" {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", script)
		out := &suspender{cancel: cancel}
		cmd.Stdout = out
		cmd.WaitDelay = delay
		if err := Run(cmd); err == nil {
			t.Error("the command was not stopped")
		}
		if !strings.HasSuffix(out.String(), "cleaned\n") {
			t.Errorf("no cleanup: output %q", out)
		}
		if cmd.WaitDelay != delay {
			t.Errorf("changed WaitDelay to %v", cmd.WaitDelay)
		}
		return
	}
	if signal.Ignored(syscall.SIGTSTP) || signal.Ignored(os.Interrupt) {
		t.Skip("the command inherits an ignored signal")
	}
	const loop = "; echo ready; while :; do sleep 0.05; done"
	for name, script := range map[string]string{
		// Ctrl-Z stops the command together with this process.
		"command": "trap 'echo cleaning; sleep 0.3; echo cleaned; exit 1' INT" + loop,
		// Ctrl-Z does not reach processes that outlive the command. This
		// one inherits the ignored interrupt, so no interrupt is too early.
		"leftover": `leader=$$; trap "" INT
(while kill -0 "$leader" 2>/dev/null; do sleep 0.01; done; echo cleaning; sleep 3; echo cleaned) &
trap 'exit 1' INT` + loop,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.run=^TestSuspendedGrace$", "-test.timeout=30s")
			cmd.Env = append(os.Environ(), "PROCTREE_GRACE="+script)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			var out strings.Builder
			cmd.Stdout = &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			pid := cmd.Process.Pid
			for {
				var status syscall.WaitStatus
				_, err := syscall.Wait4(pid, &status, syscall.WUNTRACED, nil)
				if err == syscall.EINTR {
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if !status.Stopped() {
					t.Fatalf("ended with status %d instead of stopping", status.ExitStatus())
				}
				break
			}
			time.Sleep(delay + delay/4)
			if err := syscall.Kill(pid, syscall.SIGCONT); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Errorf("%v\n%s", err, &out)
			}
		})
	}
}

// TestKill checks that a close of the kill channel ends a group that
// ignores the interrupt, whether the command itself still runs or not, and
// also when it was never interrupted.
func TestKill(t *testing.T) {
	const stubborn = `trap "" INT; echo $$; while :; do sleep 0.05; done`
	for _, tt := range []struct {
		name, script string
		cancel       bool
	}{
		{"command", stubborn, true},
		{"leftover with the output pipe", `sh -c '` + stubborn + `' & trap 'exit 1' INT; wait`, true},
		{"leftover without the output pipe", `sh -c 'trap "" INT; echo $$; exec >/dev/null 2>&1; while :; do sleep 0.05; done' & trap 'exit 1' INT; wait`, true},
		{"stopped", `trap "" INT; echo $$; while :; do kill -STOP $$; done`, true},
		{"not interrupted", stubborn, false},
		{"leftover of a command that ended", `sh -c '` + stubborn + `' &`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := exec.CommandContext(ctx, "sh", "-c", tt.script)
			cmd.WaitDelay = 30 * time.Second
			kill := make(chan struct{})
			out := &canceler{cancel: func() {
				if tt.cancel {
					cancel()
				}
				time.AfterFunc(200*time.Millisecond, func() { close(kill) })
			}}
			cmd.Stdout = out
			err := RunKill(cmd, kill)
			if tt.cancel && err == nil {
				t.Error("the command was not stopped")
			}
			if d := time.Since(out.at); d < 200*time.Millisecond || d > 15*time.Second {
				t.Errorf("returned %v after the output, want 200ms", d)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(out.String()))
			if err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(5 * time.Second); running(pid); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					syscall.Kill(pid, syscall.SIGKILL)
					t.Fatal("left the process running")
				}
			}
		})
	}
}

// TestKillEscaped checks that a process outside the group that holds the
// output pipe does not make a kill wait for all of cmd.WaitDelay.
func TestKillEscaped(t *testing.T) {
	if os.Getenv("PROCTREE_ESCAPE") != "" {
		cmd := exec.Command("sleep", "8")
		cmd.Stdout = os.Stdout
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		signal.Ignore(os.Interrupt)
		os.Stdout.WriteString("ready\n")
		time.Sleep(time.Minute)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestKillEscaped$")
	cmd.Env = append(os.Environ(), "PROCTREE_ESCAPE=1")
	cmd.WaitDelay = 30 * time.Second
	kill := make(chan struct{})
	out := &canceler{cancel: func() {
		cancel()
		time.AfterFunc(200*time.Millisecond, func() { close(kill) })
	}}
	cmd.Stdout = out
	if err := RunKill(cmd, kill); err == nil {
		t.Error("the command was not stopped")
	}
	if d := time.Since(out.at); d > 6*time.Second {
		t.Errorf("returned %v after the kill", d)
	}
}

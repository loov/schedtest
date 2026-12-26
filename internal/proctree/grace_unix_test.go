//go:build unix

package proctree

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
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

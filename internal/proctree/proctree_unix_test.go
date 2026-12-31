//go:build unix

package proctree

import (
	"context"
	"errors"
	"io"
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

// TestStopped checks that the end of the context also ends a stopped
// command, without the wait for cmd.WaitDelay.
func TestStopped(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", "trap 'exit 1' INT; kill -STOP $$; sleep 60")
	cmd.WaitDelay = 20 * time.Second
	start := time.Now()
	if err := Run(cmd); err == nil {
		t.Fatal("the command was not stopped")
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("returned after %v", d)
	}
}

// TestCancelDone checks that a cancel after the command has ended reports
// that, so that exec.Cmd.Wait keeps the result of the command.
func TestCancelDone(t *testing.T) {
	for _, script := range []string{"true", "sleep 1 &"} {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
		if err := Run(cmd); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Cancel(); !errors.Is(err, os.ErrProcessDone) {
			t.Fatalf("%s: got %v, want %v", script, err, os.ErrProcessDone)
		}
	}
}

// signaler sends a signal to this process when the command prints ready.
type signaler struct {
	strings.Builder
	sig  syscall.Signal
	sent bool
}

func (s *signaler) Write(b []byte) (int, error) {
	n, err := s.Builder.Write(b)
	if !s.sent && strings.Contains(s.String(), "ready") {
		s.sent = true
		syscall.Kill(os.Getpid(), s.sig)
	}
	return n, err
}

// TestKeys checks that the command gets the signals that a terminal sends
// to this process only. TestSignal in cmd/schedtest covers SIGTSTP, which
// stops this process too.
func TestKeys(t *testing.T) {
	for name, sig := range map[string]syscall.Signal{"QUIT": syscall.SIGQUIT, "CONT": syscall.SIGCONT} {
		if signal.Ignored(sig) {
			continue // Run does not pass it on either
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", "trap 'echo got; exit 0' "+name+"; echo ready; while :; do sleep 0.05; done")
		out := &signaler{sig: sig}
		cmd.Stdout = out
		if err := Run(cmd); err != nil || !strings.HasSuffix(out.String(), "got\n") {
			t.Errorf("%s: %v, output %q", name, err, out)
		}
		// Run has handed the command back. With -race this also checks
		// that the signal forwarder has finished reading Process.
		cmd.Process = nil
	}
}

// TestTerminalPipe checks that a command writes to a pipe instead of a
// character device such as a terminal, which would stop its group in the
// background under "stty tostop".
func TestTerminalPipe(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	cmd := exec.CommandContext(t.Context(), "sh", "-c", "test -p /dev/fd/1 && test -p /dev/fd/2")
	cmd.Stdout, cmd.Stderr = null, null
	if err := Run(cmd); err != nil {
		t.Fatal("output is not a pipe:", err)
	}
}

// TestTerminalOrder checks that standard output and error share one pipe
// when they are the same terminal, so that lines keep their order.
func TestTerminalOrder(t *testing.T) {
	open := func(name string) *os.File {
		f, err := os.OpenFile(name, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	for _, tt := range []struct {
		out, err string
		same     bool
	}{{os.DevNull, os.DevNull, true}, {os.DevNull, "/dev/zero", false}} {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", "test /dev/fd/1 -ef /dev/fd/2")
		cmd.Stdout, cmd.Stderr = open(tt.out), open(tt.err)
		if err := Run(cmd); (err == nil) != tt.same {
			t.Errorf("%s and %s: %v, want one pipe %v", tt.out, tt.err, err, tt.same)
		}
	}
}

// TestLeftover checks that a process that keeps the pipe to a terminal open
// does not turn a command that succeeded into a failure, nor hide one.
func TestLeftover(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	for script, fails := range map[string]bool{"sleep 3 &": false, "sleep 3 & exit 3": true} {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
		cmd.WaitDelay = 100 * time.Millisecond
		cmd.Stdout, cmd.Stderr = null, null
		if err := Run(cmd); (err != nil) != fails {
			t.Errorf("%s: %v", script, err)
		}
	}
}

// A command in a pipeline can leave a descendant holding the pipe
// open. The next command must see EOF once WaitDelay has elapsed.
func TestPipelineEOF(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	wait, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer wait.Close()
	defer release.Close()
	cmd := exec.CommandContext(t.Context(), "sh", "-c", "echo out; echo err >&2; read line <&3 &")
	cmd.ExtraFiles = []*os.File{wait}
	cmd.Stdout, cmd.Stderr = writer, writer
	cmd.WaitDelay = 100 * time.Millisecond
	if err := Run(cmd); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	if err := reader.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(reader); err != nil || string(got) != "out\nerr\n" {
		t.Fatalf("read %q: %v", got, err)
	}
}

// TestKeysAfterExit holds the output pipe open after the group leader has
// been reaped. Terminal keys must stop following the old group number
// even while Wait is still copying output from the child.
func TestKeysAfterExit(t *testing.T) {
	if signal.Ignored(syscall.SIGCONT) {
		t.Skip("Run ignores SIGCONT")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", `
leader=$$
(
 trap 'echo forwarded' CONT
 while kill -0 "$leader" 2>/dev/null; do sleep 0.01; done
 echo ready
 sleep 0.2
) &
`)
	out := &signaler{sig: syscall.SIGCONT}
	cmd.Stdout = out
	cmd.WaitDelay = 2 * time.Second
	if err := Run(cmd); err != nil || out.String() != "ready\n" {
		t.Fatalf("%v, output %q", err, out)
	}
}

// TestGrace checks that a process gets to finish its cleanup when the
// command ends before it.
func TestGrace(t *testing.T) {
	if script := os.Getenv("PROCTREE_LEADER"); script != "" {
		// A shell makes its background processes ignore the interrupt.
		cmd := exec.Command("sh", "-c", script)
		cmd.Stdout = os.Stdout
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute) // the interrupt ends this process
	}
	if signal.Ignored(os.Interrupt) {
		t.Skip("the command inherits the ignored interrupt")
	}
	const cleanup = `trap 'sleep 0.5; echo cleaned >"$OUT"; exit' INT; echo ready; `
	for name, script := range map[string]string{
		"with the output pipe":    cleanup + "while :; do sleep 0.05; done",
		"without the output pipe": cleanup + "exec >/dev/null 2>&1; while :; do sleep 0.05; done",
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "file")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGrace$")
			cmd.Env = append(os.Environ(), "PROCTREE_LEADER="+script, "OUT="+file)
			cmd.WaitDelay = 20 * time.Second
			out := &canceler{cancel: cancel}
			cmd.Stdout = out
			if err := Run(cmd); err == nil {
				t.Error("the command was not stopped")
			}
			if d := time.Since(out.at); d > 10*time.Second {
				t.Errorf("returned %v after the cancel", d)
			}
			if data, err := os.ReadFile(file); string(data) != "cleaned\n" {
				t.Errorf("no cleanup: %q, %v", data, err)
			}
		})
	}
}

// TestGraceEnds checks that a process that ignores the interrupt is killed
// after cmd.WaitDelay, counted from the cancel, and at once without a delay.
func TestGraceEnds(t *testing.T) {
	for _, delay := range []time.Duration{0, time.Second} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", `sh -c 'trap "" INT; echo $$; exec >/dev/null 2>&1; while :; do sleep 0.05; done' & trap 'exit 1' INT; wait`)
		cmd.WaitDelay = delay
		out := &canceler{cancel: cancel}
		cmd.Stdout = out
		if err := Run(cmd); err == nil {
			t.Error("the command was not stopped")
		}
		if d := time.Since(out.at); d < delay || d > delay+10*time.Second {
			t.Errorf("returned %v after the cancel, want %v", d, delay)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(out.String()))
		if err != nil {
			t.Fatal(err)
		}
		// The process can stay a zombie for a moment.
		for deadline := time.Now().Add(5 * time.Second); running(pid); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				syscall.Kill(pid, syscall.SIGKILL)
				t.Fatal("left the process running")
			}
		}
	}
}

// running reports whether a process exists and is not a zombie.
func running(pid int) bool {
	state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && !strings.HasPrefix(strings.TrimSpace(string(state)), "Z")
}

// canceler cancels the context of a command after its first output.
type canceler struct {
	strings.Builder
	cancel context.CancelFunc
	at     time.Time
}

func (c *canceler) Write(b []byte) (int, error) {
	n, err := c.Builder.Write(b)
	if c.at.IsZero() {
		c.at = time.Now()
		c.cancel()
	}
	return n, err
}

// TestSuspendAfterExit checks that Ctrl-Z stops this process also while it
// only waits for output of a process that outlived the command, and that
// it finishes once it continues.
func TestSuspendAfterExit(t *testing.T) {
	if os.Getenv("PROCTREE_SUSPEND") != "" {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", `
leader=$$
(
 while kill -0 "$leader" 2>/dev/null; do sleep 0.01; done
 echo ready
 sleep 1
) &
`)
		out := &signaler{sig: syscall.SIGTSTP}
		cmd.Stdout = out
		cmd.WaitDelay = 10 * time.Second
		if err := Run(cmd); err != nil || out.String() != "ready\n" {
			t.Fatalf("%v, output %q", err, out)
		}
		return
	}
	if signal.Ignored(syscall.SIGTSTP) {
		t.Skip("Run ignores SIGTSTP")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestSuspendAfterExit$", "-test.timeout=30s")
	cmd.Env = append(os.Environ(), "PROCTREE_SUSPEND=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	defer cmd.Process.Release()
	wait := func(options int) syscall.WaitStatus {
		t.Helper()
		for {
			var status syscall.WaitStatus
			_, err := syscall.Wait4(pid, &status, options, nil)
			if err == nil {
				return status
			}
			if err != syscall.EINTR {
				t.Fatal(err)
			}
		}
	}
	if status := wait(syscall.WUNTRACED); !status.Stopped() {
		t.Fatalf("ended with status %d instead of stopping", status.ExitStatus())
	}
	if err := syscall.Kill(pid, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	if status := wait(0); status.ExitStatus() != 0 {
		t.Fatalf("ended with status %d after it continued", status.ExitStatus())
	}
}

// One Ctrl-Z must suspend both groups before their shared parent
// stops. A second stop after the parent resumes would strand a group.
func TestParallelSuspend(t *testing.T) {
	if signal.Ignored(syscall.SIGTSTP) || signal.Ignored(syscall.SIGCONT) {
		t.Skip("job control ignored")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if dir := os.Getenv("PROCTREE_PARALLEL"); dir != "" {
		done := make(chan error, 2)
		for _, name := range []string{"a", "b"} {
			go func() {
				cmd := exec.CommandContext(ctx, "sh", "-c", `trap 'exit 0' CONT; echo $$ > "$1"; while :; do sleep 0.05; done`, "sh", filepath.Join(dir, name))
				cmd.WaitDelay = time.Second
				done <- Run(cmd)
			}()
		}
		for range 2 {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
		return
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestParallelSuspend$")
	cmd.Env = append(os.Environ(), "PROCTREE_PARALLEL="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var groups []int
	defer func() {
		if t.Failed() {
			cmd.Process.Kill()
			for _, pid := range groups {
				syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
	}()
	wait := func(ready func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ready(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("did not suspend both commands")
			}
		}
	}
	for _, name := range []string{"a", "b"} {
		wait(func() bool {
			data, _ := os.ReadFile(filepath.Join(dir, name))
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				groups = append(groups, pid)
				return true
			}
			return false
		})
	}
	if err := cmd.Process.Signal(syscall.SIGTSTP); err != nil {
		t.Fatal(err)
	}
	for _, pid := range append(groups, cmd.Process.Pid) {
		wait(func() bool {
			out, err := exec.CommandContext(ctx, "ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
			return err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "T")
		})
	}
	if err := cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("one resume did not release both commands")
	}
}

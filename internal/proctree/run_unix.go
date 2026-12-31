//go:build unix

package proctree

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/loov/schedtest/internal/command"
)

// A test launched by schedtest already belongs to the CLI's process
// group. Its builds, compiled test children and fuzz workers must stay
// in that group. The host can die before canceling their contexts.
var inTestGroup = command.Current.Reports != ""

// run runs cmd in its own process group and interrupts the whole group
// when the context of cmd ends. It then waits for the group, and kills what
// is left after cmd.WaitDelay, or when kill is closed.
//
// The group runs in the background of the terminal, so a process in it that
// opens /dev/tty stops when it reads, and with "stty tostop" when it writes.
// For that reason output to a terminal goes through a pipe to this process.
func run(cmd *exec.Cmd, kill <-chan struct{}) error {
	if inTestGroup {
		return cmd.Run()
	}
	delay := cmd.WaitDelay
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, stderr := forwardedOutput(cmd.Stdout, delay), forwardedOutput(cmd.Stderr, delay)
	if stdout != nil {
		cmd.Stdout = struct{ io.Writer }{cmd.Stdout} // not an *os.File, so exec copies it
	}
	if stderr != nil {
		cmd.Stderr = struct{ io.Writer }{cmd.Stderr}
	}
	if stdout != nil && stderr != nil && os.SameFile(stdout, stderr) {
		// Equal writers share one pipe, which keeps the output in order.
		cmd.Stderr = cmd.Stdout
	}
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
			return err
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		// A stopped process gets the interrupt once it continues.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGCONT)
		if err == syscall.ESRCH || err == syscall.EPERM {
			// Every process has ended. Darwin reports EPERM until the
			// parent has waited for the last one.
			return os.ErrProcessDone
		}
		if err != nil {
			return err
		}
		// Wait does not return before this function does, and starts its
		// own timer only then. That timer also runs while this process is
		// suspended, so wait for the group here. What is left of the delay
		// is for a pipe that a process outside the group holds.
		rest := grace(cmd.Process, delay, kill)
		select {
		case <-kill:
			rest = 0 // the loop below can kill the group first
		default:
		}
		if delay > 0 {
			cmd.WaitDelay = max(rest, min(delay, time.Second))
		}
		return nil
	}
	if err := terminalJobs.start(cmd); err != nil {
		return err
	}
	defer terminalJobs.remove(cmd.Process)
	done := make(chan error)
	go func() { done <- cmd.Wait() }()
	killed := kill
	for {
		select {
		case err := <-done:
			cmd.WaitDelay = delay
			return err
		case <-killed:
			// Processes that outlived the leader can hold the output
			// pipe also when nothing interrupted them.
			killGroup(cmd.Process)
			killed = nil
		}
	}
}

// Terminal signals belong to the whole process. Forward each one to
// every active group before stopping the parent exactly once.
var terminalJobs jobs

type jobs struct {
	mu      sync.Mutex
	keys    chan os.Signal
	leaders map[*os.Process]bool
}

func (j *jobs) start(cmd *exec.Cmd) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.keys == nil {
		j.leaders = make(map[*os.Process]bool)
		j.keys = make(chan os.Signal, 4)
		for _, sig := range []os.Signal{syscall.SIGQUIT, syscall.SIGTSTP, syscall.SIGCONT} {
			if !signal.Ignored(sig) {
				signal.Notify(j.keys, sig)
			}
		}
		go j.forward(j.keys)
	}
	if err := cmd.Start(); err != nil {
		j.stopIfIdle()
		return err
	}
	j.leaders[cmd.Process] = true
	return nil
}

func (j *jobs) remove(p *os.Process) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.leaders, p)
	j.stopIfIdle()
}

func (j *jobs) stopIfIdle() {
	if len(j.leaders) == 0 {
		signal.Stop(j.keys)
		close(j.keys)
		j.keys = nil
	}
}

func (j *jobs) forward(keys chan os.Signal) {
	for sig := range keys {
		j.mu.Lock()
		if keys != j.keys {
			j.mu.Unlock()
			return // This notification predates all current commands.
		}
		for p := range j.leaders {
			// Wait can reap a leader long before it finishes copying
			// output. Avoid signaling a reused group number then.
			if p.Signal(syscall.Signal(0)) == nil {
				syscall.Kill(-p.Pid, sig.(syscall.Signal))
			}
		}
		if sig == syscall.SIGTSTP {
			// Notify replaced the default action. Stop even if only
			// orphaned processes holding our output pipes remain.
			syscall.Kill(os.Getpid(), syscall.SIGSTOP)
		}
		j.mu.Unlock()
	}
}

// grace waits until the group of leader has ended. It kills what is left
// after delay, or as soon as the leader has ended if that is zero, and at
// once when kill is closed. It returns the rest of the delay.
func grace(leader *os.Process, delay time.Duration, kill <-chan struct{}) time.Duration {
	const poll = 10 * time.Millisecond
	rest := delay
	last := time.Now()
	for polls := 1; ; polls++ {
		ended := leader.Signal(syscall.Signal(0)) != nil
		if ended && !outlived(leader.Pid) {
			return rest
		}
		// This reads all of /proc, so do it less often.
		if ended && polls%10 == 0 && zombies(leader.Pid) {
			return rest
		}
		if rest <= 0 && (ended || delay > 0) {
			killGroup(leader)
			return 0
		}
		select {
		case <-kill:
			killGroup(leader)
			return 0
		case <-time.After(poll):
		}
		// A longer step means that this process was suspended, perhaps
		// together with the group.
		now := time.Now()
		rest -= min(now.Sub(last), 10*poll)
		last = now
	}
}

// killGroup kills what is left of the group of leader.
func killGroup(leader *os.Process) {
	if leader.Signal(syscall.Signal(0)) == nil || outlived(leader.Pid) {
		syscall.Kill(-leader.Pid, syscall.SIGKILL)
	}
}

// outlived reports whether the group of a leader that has ended still has
// processes. The group keeps its number, so if a process has the PID of the
// leader, it belongs to a new group.
func outlived(leader int) bool {
	return syscall.Kill(leader, 0) == syscall.ESRCH && syscall.Kill(-leader, 0) == nil
}

// Copy terminal output from the foreground. With a deadline, also copy
// output to pipes so WaitDelay can close the child's end even when a
// descendant keeps writing. Without a deadline, let the next command in
// the pipeline read from the child directly.
func forwardedOutput(w io.Writer, delay time.Duration) os.FileInfo {
	f, ok := w.(*os.File)
	if !ok {
		return nil
	}
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	if info.Mode()&os.ModeCharDevice != 0 || delay > 0 && info.Mode()&os.ModeNamedPipe != 0 {
		return info
	}
	return nil
}

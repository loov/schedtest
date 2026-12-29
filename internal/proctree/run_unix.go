//go:build unix

package proctree

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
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
	stdout, stderr := terminal(cmd.Stdout), terminal(cmd.Stderr)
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
	// Keys in the terminal do not reach the group either. Pass on Ctrl-\,
	// which makes a Go program print its goroutines, and Ctrl-Z with the
	// SIGCONT that ends it.
	keys := make(chan os.Signal, 4)
	for _, sig := range []os.Signal{syscall.SIGQUIT, syscall.SIGTSTP, syscall.SIGCONT} {
		if !signal.Ignored(sig) {
			signal.Notify(keys, sig)
		}
	}
	defer signal.Stop(keys)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Wait can reap the leader long before it finishes copying output.
	// Check the Process before forwarding a key so we do not keep using
	// its group number through that interval. Unix provides no atomic
	// check and group signal, so reuse between the calls is still possible.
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
		case sig := <-keys:
			if cmd.Process.Signal(syscall.Signal(0)) == nil {
				syscall.Kill(-cmd.Process.Pid, sig.(syscall.Signal))
			}
			if sig == syscall.SIGTSTP {
				// Notify replaced the default action. Stop also when only
				// processes that outlived the leader are left. They keep
				// running, so they need no SIGCONT later.
				syscall.Kill(os.Getpid(), syscall.SIGSTOP)
			}
		}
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

// terminal describes w if it is a character device, or returns nil.
func terminal(w io.Writer) os.FileInfo {
	if f, ok := w.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			return info
		}
	}
	return nil
}

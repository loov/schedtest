//go:build unix

package proctree

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// run runs cmd in its own process group and interrupts the whole group
// when the context of cmd ends.
//
// The group runs in the background of the terminal, so a process in it that
// opens /dev/tty stops when it reads, and with "stty tostop" when it writes.
// For that reason output to a terminal goes through a pipe to this process.
func run(cmd *exec.Cmd) error {
	canceled := false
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
		canceled = true
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		// A stopped process gets the interrupt once it continues.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGCONT)
		if err == syscall.ESRCH || err == syscall.EPERM {
			// Every process has ended. Darwin reports EPERM until the
			// parent has waited for the last one.
			return os.ErrProcessDone
		}
		return err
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
	for {
		select {
		case err := <-done:
			if canceled && syscall.Kill(cmd.Process.Pid, 0) == syscall.ESRCH {
				// Wait gave up on processes that ignore the interrupt.
				// Skip this last kill if another leader has the PID.
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			return err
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

// terminal describes w if it is a character device, or returns nil.
func terminal(w io.Writer) os.FileInfo {
	if f, ok := w.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			return info
		}
	}
	return nil
}

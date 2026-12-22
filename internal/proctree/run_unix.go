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
	for _, w := range []*io.Writer{&cmd.Stdout, &cmd.Stderr} {
		if f, ok := (*w).(*os.File); ok {
			if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
				*w = struct{ io.Writer }{f} // not an *os.File, so exec copies it
			}
		}
	}
	cmd.Cancel = func() error {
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
	defer close(keys)
	defer signal.Stop(keys)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		for sig := range keys {
			syscall.Kill(-cmd.Process.Pid, sig.(syscall.Signal))
			if sig == syscall.SIGTSTP {
				syscall.Kill(os.Getpid(), syscall.SIGSTOP)
			}
		}
	}()
	err := cmd.Wait()
	if canceled {
		// Wait gave up on processes that ignore the interrupt.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return err
}

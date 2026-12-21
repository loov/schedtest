//go:build unix

package main

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// runTree runs cmd in its own process group and interrupts the whole group
// when the context of cmd ends. The go command does not pass a signal on,
// so its test binary would keep running.
//
// The group runs in the background of the terminal, so a test that reads
// from /dev/tty hangs.
func runTree(cmd *exec.Cmd) error {
	canceled := false
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		canceled = true
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	}
	// Keys in the terminal do not reach the group either. Pass on Ctrl-\,
	// which prints the goroutines of a test that hangs, and Ctrl-Z with the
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

//go:build !unix && !windows

package proctree

import (
	"os"
	"os/exec"
)

// run runs cmd, interrupts it when its context ends and kills it when kill
// is closed.
func run(cmd *exec.Cmd, kill <-chan struct{}) error {
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-kill:
			cmd.Process.Kill()
		case <-done:
		}
	}()
	return cmd.Wait()
}

//go:build !unix && !windows

package proctree

import (
	"os"
	"os/exec"
)

// run runs cmd and interrupts it when its context ends.
func run(cmd *exec.Cmd) error {
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	return cmd.Run()
}

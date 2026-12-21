//go:build !unix && !windows

package main

import (
	"os"
	"os/exec"
)

// runTree runs cmd and interrupts it when its context ends.
func runTree(cmd *exec.Cmd) error {
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	return cmd.Run()
}

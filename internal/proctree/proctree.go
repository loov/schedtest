// Package proctree runs a command together with the processes it starts and
// stops them all at once. The go command needs this, since it does not pass
// an interrupt on to the test binaries it runs.
package proctree

import (
	"errors"
	"os/exec"
)

// Run is cmd.Run for a cmd from exec.CommandContext. When the context ends,
// it stops the processes that cmd started as well. Run replaces cmd.Cancel.
// On Unix it replaces cmd.SysProcAttr and a cmd.Stdout or cmd.Stderr that
// is a terminal. On Windows it copies cmd.SysProcAttr to start suspended.
//
// Unix has a process group for them, which gets an interrupt and, after
// cmd.WaitDelay, a kill. Processes that outlive a cmd that ends by itself
// keep running there. Windows has a job object, which ends them at once,
// also when this process dies, and ends those left over when Run returns.
// Other systems interrupt only cmd itself.
//
// A process that outlives cmd and holds a pipe for its output delays Run by
// cmd.WaitDelay at most. That is not an error, but Run then drops what the
// process still writes.
func Run(cmd *exec.Cmd) error {
	err := run(cmd)
	if errors.Is(err, exec.ErrWaitDelay) {
		// Wait returns this only after cmd itself succeeded.
		return nil
	}
	return err
}

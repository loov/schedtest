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
// is a terminal or, with a positive WaitDelay, a pipe. On Windows it
// copies cmd.SysProcAttr to start suspended.
//
// On Unix a test launched by schedtest keeps its children in the group
// that the command supervises. Otherwise Run creates its own group
// and interrupts that group when the context ends. Run then returns
// once the whole group has ended, and kills what is left of it cmd.WaitDelay
// after the interrupt, or as soon as cmd has ended if that is zero. Time for
// which this process is suspended does not count toward that. On Linux the
// group has ended when only zombies are left. Other systems can take the full
// delay when the parent of a dead process never waits for it.
// Processes that outlive a cmd that ends by itself keep running there.
// Windows has a job object, which ends them at once without an interrupt or
// a delay, also when this process dies, and ends those left over when Run
// returns. Other systems interrupt only cmd itself.
//
// A process that outlives cmd and holds a pipe for its output delays Run by
// cmd.WaitDelay at most. That is not an error, but Run then drops what the
// process still writes.
func Run(cmd *exec.Cmd) error { return RunKill(cmd, nil) }

// RunKill is Run with a way to cut the delay after an interrupt short. When
// kill is closed, Unix kills the process group at once and Windows has
// nothing left to do, since the end of the context already ended the job.
// Other systems kill only cmd itself.
func RunKill(cmd *exec.Cmd, kill <-chan struct{}) error {
	err := run(cmd, kill)
	if errors.Is(err, exec.ErrWaitDelay) {
		// Wait returns this only after cmd itself succeeded.
		return nil
	}
	return err
}

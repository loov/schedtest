//go:build unix

package proctree

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// RunBinary runs a freshly written executable with Run. A concurrent
// fork can inherit the writable descriptor until it reaches exec,
// even after the writer has closed the file. Retry only failed starts,
// with a fresh command each time. Never repeat a running test.
func RunBinary(ctx context.Context, command func() *exec.Cmd) error {
	for delay := time.Millisecond; ; delay *= 2 {
		cmd := command()
		err := Run(cmd)
		if cmd.Process != nil || !errors.Is(err, syscall.ETXTBSY) || delay > 128*time.Millisecond {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

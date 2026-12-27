//go:build !unix

package proctree

import (
	"context"
	"os/exec"
)

// RunBinary runs a freshly written executable with Run.
func RunBinary(ctx context.Context, command func() *exec.Cmd) error {
	return Run(command())
}

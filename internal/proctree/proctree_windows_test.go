package proctree

import (
	"context"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// Even a command that immediately starts children must join the job first.
func TestSuspendedStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	attr := &syscall.SysProcAttr{HideWindow: true}
	cmd := exec.CommandContext(ctx, "cmd", "/c", "exit 0")
	cmd.SysProcAttr = attr
	if err := Run(cmd); err != nil {
		t.Fatal(err)
	}
	const createSuspended = 0x4
	if cmd.SysProcAttr.CreationFlags&createSuspended == 0 {
		t.Error("command could run before job assignment")
	}
	if !cmd.SysProcAttr.HideWindow || attr.CreationFlags != 0 {
		t.Error("changed caller's process attributes")
	}
}

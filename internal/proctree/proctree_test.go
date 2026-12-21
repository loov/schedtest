package proctree

import (
	"bytes"
	"context"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// TestRun checks that the end of the context also ends the processes that
// the command started. The child inherits the output pipe, so Run returns
// early only when the child ends too.
func TestRun(t *testing.T) {
	args := []string{"sh", "-c", "sleep 60; true"}
	switch runtime.GOOS {
	case "windows":
		args = []string{"cmd", "/c", "ping -n 60 127.0.0.1"}
	case "plan9", "js", "wasip1":
		t.Skip("no process groups")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.WaitDelay = 20 * time.Second
	cmd.Stdout = new(bytes.Buffer)
	start := time.Now()
	if err := Run(cmd); err == nil {
		t.Fatal("the command was not stopped")
	}
	if d := time.Since(start); d < time.Second || d > 15*time.Second {
		t.Fatalf("returned after %v", d)
	}
}

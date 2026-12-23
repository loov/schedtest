package proctree

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestExit checks that Run returns the result of a command that ends by
// itself.
func TestExit(t *testing.T) {
	for _, code := range []int{0, 3} {
		args := []string{"sh", "-c", "echo out; exit " + strconv.Itoa(code)}
		switch runtime.GOOS {
		case "windows":
			args = []string{"cmd", "/c", "echo out& exit " + strconv.Itoa(code)}
		case "plan9", "js", "wasip1":
			t.Skip("no shell")
		}
		var out strings.Builder
		cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
		cmd.Stdout = &out
		err := Run(cmd)
		exit, _ := errors.AsType[*exec.ExitError](err)
		if code == 0 && err != nil || code != 0 && (exit == nil || exit.ExitCode() != code) || strings.TrimSpace(out.String()) != "out" {
			t.Errorf("exit %d: got %v and output %q", code, err, &out)
		}
	}
}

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
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("returned before cancellation: %v", ctx.Err())
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("returned after %v", d)
	}
}

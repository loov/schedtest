package main

import (
	"bytes"
	"context"
	"os/exec"
	"testing"
	"time"
)

// TestRunTree checks that the end of the context also ends the processes
// that the command started. ping inherits the output pipe, so runTree
// returns early only when ping ends too.
func TestRunTree(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmd", "/c", "ping -n 60 127.0.0.1")
	cmd.Stdout = new(bytes.Buffer)
	start := time.Now()
	if err := runTree(cmd); err == nil {
		t.Fatal("the command was not stopped")
	}
	if d := time.Since(start); d < time.Second || d > 30*time.Second {
		t.Fatalf("returned after %v", d)
	}
}

//go:build unix

package gosource

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCancelCompiler(t *testing.T) {
	if signal.Ignored(os.Interrupt) {
		t.Skip("interrupt ignored")
	}
	dir := t.TempDir()
	const script = `#!/bin/sh
sh -c 'trap "echo stopped; exit 0" INT; touch ready; sleep 3'
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	out, err := (Build{Context: ctx}).goCommand(dir, "list", "-export")
	if err == nil || !strings.Contains(string(out), "stopped") {
		t.Fatalf("compiler did not receive interrupt: %q, %v", out, err)
	}
}

package proctree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRunBinary(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip(err)
	}
	path := filepath.Join(t.TempDir(), "compiled.test")
	for _, tc := range []struct {
		name, script       string
		busy, cancel, exit bool
		attempts           int
		want               error
	}{
		{name: "busy", script: "exit 0", busy: true, attempts: 2},
		{name: "cancel", script: "exit 0", busy: true, cancel: true, attempts: 1, want: context.Canceled},
		{name: "failed", script: "exit 1", exit: true, attempts: 1},
		{name: "missing", attempts: 1, want: os.ErrNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := path + tc.name
			if tc.script != "" {
				if err := os.WriteFile(file, []byte("#!"+sh+"\n"+tc.script+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			var held *os.File
			if tc.busy {
				var err error
				held, err = os.OpenFile(file, os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Close()
				if err := exec.CommandContext(t.Context(), file).Run(); !errors.Is(err, syscall.ETXTBSY) {
					t.Fatalf("expected a busy executable: %v", err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			attempts := 0
			err := RunBinary(ctx, func() *exec.Cmd {
				attempts++
				if attempts == 2 && held != nil {
					if err := held.Close(); err != nil {
						t.Fatal(err)
					}
				}
				if tc.cancel {
					cancel()
					return exec.CommandContext(t.Context(), file)
				}
				return exec.CommandContext(ctx, file)
			})
			if attempts != tc.attempts {
				t.Fatalf("%d attempts, want %d", attempts, tc.attempts)
			}
			if tc.exit {
				if _, ok := errors.AsType[*exec.ExitError](err); !ok {
					t.Fatal(err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
}

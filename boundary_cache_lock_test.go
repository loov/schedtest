//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || windows

package schedtest

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Kill the lock owner without letting it run any deferred cleanups.
// A waiter can still build, and a different variant has its own slot.
func TestChildBuildLock(t *testing.T) {
	const holder = "SCHEDTEST_TEST_BUILD_HOLDER"
	if path := os.Getenv(holder); path != "" {
		f, err := lockChildBuild(t.Context(), path)
		if err != nil || f == nil {
			t.Fatalf("lock: %v", err)
		}
		defer f.Close()
		if _, err := os.Stdout.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	path := childCachePath(nil)
	if path == "" {
		t.Fatal("missing cache path")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, bin, "-test.run=^TestChildBuildLock$")
	cmd.Env = append(cmd.Environ(), holder+"="+path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			stdin.Close()
			cmd.Wait()
		}
	}()
	var ready [1]byte
	if _, err := io.ReadFull(stdout, ready[:]); err != nil || ready[0] != 1 {
		t.Fatalf("holder failed to acquire lock: %v, %v", ready, err)
	}

	waiting, stop := context.WithTimeout(ctx, 75*time.Millisecond)
	defer stop()
	if f, err := lockChildBuild(waiting, path); !errors.Is(err, context.DeadlineExceeded) || f != nil {
		t.Fatalf("waiting for busy lock: %v, %v", f, err)
	}
	other := boundaryCache{path: childCachePath(sourceVariants{{id: "other"}})}
	other.write([]byte("binary"))
	f, err := lockChildBuild(ctx, other.path)
	if err != nil || f == nil {
		t.Fatalf("unrelated lock: %v", err)
	}
	defer f.Close()
	if got := other.read(); string(got) != "binary" {
		t.Fatal("missing unrelated binary")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("holder exited normally")
	}
	next, err := lockChildBuild(ctx, path)
	if err != nil || next == nil {
		t.Fatalf("lock after crash: %v", err)
	}
	next.Close()
}

func TestUnavailableBuildLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry")
	// A directory cannot be opened as an exclusive lock file.
	if err := os.Mkdir(path+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", path} {
		if lock, err := lockChildBuild(t.Context(), name); err != nil || lock != nil {
			t.Errorf("%q: expected unlocked fallback, got %v, %v", name, lock, err)
		}
	}
}

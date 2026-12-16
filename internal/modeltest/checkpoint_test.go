package modeltest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// stepLostUpdate splits a counter update across steps so a resumed search can
// still discover the lost write.
func stepLostUpdate(s *schedtest.Scenario) {
	var count, writes int
	s.Group("increment", 2, func(a *schedtest.Actor) {
		a.Step("read")
		old := count
		a.Step("write")
		count = old + 1
		writes++
	})
	s.Invariant(func() bool { return count == writes })
}

// TestCheckpointAcrossProcesses rejects a checkpoint from another process even
// when each process compiled its first machine and the local IDs match.
func TestCheckpointAcrossProcesses(t *testing.T) {
	path := os.Getenv("SCHEDTEST_CHECKPOINT_TEST_FILE")
	if path == "" {
		t.Setenv("SCHEDTEST_CHECKPOINT_TEST_FILE", filepath.Join(t.TempDir(), "checkpoint"))
		for range 2 {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCheckpointAcrossProcesses$")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		}
		return
	}

	m, err := schedtest.Compile(stepLostUpdate)
	if err != nil {
		t.Fatal(err)
	}
	cp := &schedtest.Checkpoint{ID: "lost:v1"}
	opts := schedtest.Options{Checkpoint: cp, MaxRuns: 1}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := m.Explore(opts); err != nil || cp.Done() {
			t.Fatal("expected an unfinished search", err)
		}
		data, err := cp.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := cp.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(opts); err == nil || !strings.Contains(err.Error(), "another compiled machine") {
		t.Fatal("resumed in another process:", err)
	}
}

// TestCheckpointRecompiled rejects reuse after recompilation because state IDs
// belong to one machine.
func TestCheckpointRecompiled(t *testing.T) {
	compile := func() schedtest.Machine[schedtest.ModelState] {
		m, err := schedtest.Compile(stepLostUpdate)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	// resume runs one path per chunk through a serialized checkpoint and
	// returns the first error.
	resume := func(next func() schedtest.Machine[schedtest.ModelState]) error {
		opts := schedtest.Options{MaxRuns: 1, Checkpoint: &schedtest.Checkpoint{ID: "lost:v1"}}
		for n := 0; !opts.Checkpoint.Done(); n++ {
			if n > 16 {
				t.Fatal("stuck")
			}
			if _, err := next().Explore(opts); err != nil {
				return err
			}
			data, err := opts.Checkpoint.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			opts.Checkpoint = &schedtest.Checkpoint{ID: "lost:v1"}
			if err := opts.Checkpoint.UnmarshalBinary(data); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}

	m := compile()
	var failure *schedtest.Failure
	if err := resume(func() schedtest.Machine[schedtest.ModelState] { return m }); !errors.As(err, &failure) {
		t.Fatal("missed the lost update:", err)
	}
	err := resume(compile)
	if err == nil || !strings.Contains(err.Error(), "another compiled machine") {
		t.Fatal("resumed on a recompiled machine:", err)
	}
}

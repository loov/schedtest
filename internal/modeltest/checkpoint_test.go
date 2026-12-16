package modeltest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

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

// State IDs are local to one machine, so a checkpoint saved by one
// compilation must not resume on another.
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

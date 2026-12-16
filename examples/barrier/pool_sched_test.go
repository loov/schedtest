package barrier

import (
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Batch Pool.Work*2 Pool.Report

func TestBatch(t *testing.T) {
	m := newBatch()
	m.Initial.World.done.Add(2)
	m.Check = func(s batchState) error {
		// The output opens once, and a finished reporter saw both jobs.
		if s.World.opened > 1 || s.A1[0].PC < 0 && s.World.reported != 2 {
			return schedtest.Violation("partial report")
		}
		return nil
	}
	copied := m.Test(t, schedtest.Options{})
	undo := m.Test(t, schedtest.Options{Compact: true, Audit: true})
	replay := m.Test(t, schedtest.Options{Replay: true, Exact: true})
	if copied != undo || copied.States != replay.States || copied.Runs != replay.Runs {
		t.Fatal(copied, undo, replay)
	}
}

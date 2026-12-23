package barrier

import (
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Batch Pool.Work*2 Pool.Report

// TestBatch checks that the output opens once and the reporter sees both jobs
// under copying, rollback and replay.
func TestBatch(t *testing.T) {
	m := newBatch()
	m.Initial.World.done.Add(2)
	m.Check = func(s batchState) error {
		// The output opens once, and a finished reporter saw both jobs.
		if s.World.opened > 1 || s.A1[0].PC < 0 && (s.World.reported != 2 || s.World.opened != 1) {
			return schedtest.Violation("partial report")
		}
		return nil
	}
	copied := m.Test(t, schedtest.Options{})
	undo := m.Test(t, schedtest.Options{Compact: true, Audit: true})
	replay := m.Replay(t, schedtest.Options{Exact: true})
	if copied != undo || copied.States != replay.States || copied.Runs != replay.Runs {
		t.Fatal(copied, undo, replay)
	}
}

func TestPool(t *testing.T) {
	p := NewPool(2)
	go p.Work()
	go p.Work()
	p.Report()
	if p.opened != 1 || p.reported != 2 {
		t.Fatal(p.opened, p.reported)
	}
}

package barrier

import (
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Pool Task.Work*2 Task.Inspect

func TestBarrier(t *testing.T) {
	m := newPool()
	m.Initial.World.ready.Add(2)
	m.Check = func(s poolState) error {
		if s.World.started > 1 || s.A1[0].PC < 0 && s.World.finished != 2 {
			return schedtest.Violation("partial result")
		}
		return nil
	}
	copied := schedtest.Test(t, m)
	undo := schedtest.Test(t, m, schedtest.Compact, schedtest.Audit)
	replay := schedtest.Test(t, m, schedtest.Replay, schedtest.Exact)
	if copied != undo || copied.States != replay.States || copied.Runs != replay.Runs {
		t.Fatal(copied, undo, replay)
	}
}

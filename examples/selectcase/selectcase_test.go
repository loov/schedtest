package selectcase

import (
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

// TestJobResult compares replay with copied schedules and checks that both
// delivery and cancellation can win.
func TestJobResult(t *testing.T) {
	p := newJobResult()
	// outcome pairs the selected value with the schedule that produced it.
	type outcome struct {
		path  string
		value int
	}
	var paths []outcome
	var value int
	terminal := p.Terminal
	p.Terminal = func(s jobResultState) error {
		if err := terminal(s); err != nil {
			return err
		}
		h := s.World.outcomes
		if h.N != 1 || h.Data[0] != 7 && h.Data[0] != cancelled {
			return schedtest.Violation("expected one delivery or cancellation")
		}
		value = h.Data[0]
		return nil
	}
	opts := schedtest.Options{
		Exhaustive: true,
		Trace: func(path []schedtest.Choice) {
			paths = append(paths, outcome{schedtest.Schedule(path), value})
		},
	}
	p.Test(t, opts)
	copied := paths
	paths = nil
	p.Replay(t, opts)
	if !slices.Equal(paths, copied) {
		t.Fatalf("replay visited %v, copies visited %v", paths, copied)
	}
	delivered := slices.ContainsFunc(copied, func(o outcome) bool { return o.value == 7 })
	cancelled := slices.ContainsFunc(copied, func(o outcome) bool { return o.value == -1 })
	if !delivered || !cancelled {
		t.Fatalf("expected both delivery and cancellation, got %v", copied)
	}
}

// TestJobResultAgainstGo compares a generated select with Go channels when
// exactly one case is ready. TestJobResult covers competing cases.
func TestJobResultAgainstGo(t *testing.T) {
	// Each actor first takes its entry step, then its channel operation.
	for _, schedule := range []string{"0,0,2,2", "1,1,2,2"} {
		data := make(chan int, 1)
		cancel := make(chan bool, 1)
		if schedule == "0,0,2,2" {
			data <- 7
		} else {
			close(cancel)
		}
		var want int
		select {
		case want = <-data:
		case <-cancel:
			want = -1
		}

		plan := newJobResult()
		var got []int
		invariant := plan.Check
		plan.Check = func(s jobResultState) error {
			if err := invariant(s); err != nil {
				return err
			}
			h := s.World.outcomes
			got = h.Data[:h.N]
			return nil
		}
		if _, err := plan.Explore(schedtest.Options{Schedule: schedule}); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("schedule %s recorded %v, native select returned %d", schedule, got, want)
		}
	}
}

// TestQueuedResult checks that the first wakeup decides the select and that
// cancellation leaves the later value unread.
func TestQueuedResult(t *testing.T) {
	m := newQueuedResult()
	var got queuedResultState
	// Keep the scenario's invariant: replacing Check would drop it.
	invariant := m.Check
	m.Check = func(s queuedResultState) error { got = s; return invariant(s) }
	if _, err := m.Explore(schedtest.Options{Schedule: "0,0,1,1,2,2,0"}); err != nil {
		t.Fatal(err)
	}
	if got.World.got != 7 || got.World.unread != 0 {
		t.Fatal(got)
	}
	if _, err := m.Explore(schedtest.Options{Schedule: "0,0,2,2,1,1,0"}); err != nil {
		t.Fatal(err)
	}
	if got.World.got != -1 || got.World.unread != 1 {
		t.Fatal(got)
	}
	full := m.Test(t, schedtest.Options{})
	if s := m.Test(t, schedtest.Options{Compact: true, Audit: true}); s != full {
		t.Fatal(s, full)
	}
	if s := m.Replay(t, schedtest.Options{Exact: true}); s.States != full.States || s.Runs != full.Runs {
		t.Fatal(s, full)
	}
}

// TestStream compares the copied and replayed paths through a one-slot stream.
func TestStream(t *testing.T) {
	m := newStream()
	terminal := m.Terminal
	m.Terminal = func(s streamState) error {
		if err := terminal(s); err != nil {
			return err
		}
		if s.World.order != 123 {
			return schedtest.Violation("expected records 1, 2 and 3 in order")
		}
		return nil
	}
	full := m.Test(t, schedtest.Options{Verify: true})
	if s := m.Replay(t, schedtest.Options{Exact: true}); s.States != full.States || s.Runs != full.Runs {
		t.Fatal(s, full)
	}
}

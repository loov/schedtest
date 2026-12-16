package selectcase

import (
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func TestJobResult(t *testing.T) {
	p := newJobResult()
	type outcome struct {
		path  string
		value int
	}
	var paths []outcome
	var value int
	p.Check = func(s jobResultState) error {
		h := s.World.outcomes
		if h.N != 1 {
			value = 0
		} else {
			value = h.Data[0]
		}
		return nil
	}
	opts := schedtest.WithOptions(schedtest.Options{
		Exhaustive: true,
		Trace: func(path []schedtest.Choice) {
			paths = append(paths, outcome{schedtest.Schedule(path), value})
		},
	})
	var copied []outcome
	for i, engine := range [][]schedtest.Option{{opts}, {opts, schedtest.Replay}} {
		paths = nil
		schedtest.Test(t, p, engine...)
		if i == 0 {
			copied = paths
		} else if !slices.Equal(paths, copied) {
			t.Fatalf("replay visited %v, copies visited %v", paths, copied)
		}
	}
	delivered := slices.ContainsFunc(copied, func(o outcome) bool { return o.value == 7 })
	cancelled := slices.ContainsFunc(copied, func(o outcome) bool { return o.value == -1 })
	if !delivered || !cancelled {
		t.Fatalf("expected both delivery and cancellation, got %v", copied)
	}
}

// Compare with real Go channels while only one case can fire. When both
// are ready, TestSelect checks that exploration offers both outcomes.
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
		plan.Check = func(s jobResultState) error {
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

func TestQueuedResult(t *testing.T) {
	m := newQueuedResult()
	var got queuedResultState
	m.Check = func(s queuedResultState) error { got = s; return nil }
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
	full := schedtest.Test(t, m)
	if s := schedtest.Test(t, m, schedtest.Compact, schedtest.Audit); s != full {
		t.Fatal(s, full)
	}
	if s := schedtest.Test(t, m, schedtest.Exact, schedtest.Replay); s.States != full.States || s.Runs != full.Runs {
		t.Fatal(s, full)
	}
}

func TestStream(t *testing.T) {
	m := newStream()
	full := schedtest.Test(t, m, schedtest.VerifyReductions())
	if s := schedtest.Test(t, m, schedtest.Exact, schedtest.Replay); s.States != full.States || s.Runs != full.Runs {
		t.Fatal(s, full)
	}
}

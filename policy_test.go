package schedtest

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// twoWriters gives each of two actors two writes so schedules can differ in
// preemption count.
func twoWriters() Machine[[2]int] {
	return Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if s[i] < 2 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int { s[c.Actor]++; return s }}
}

// TestBound checks that a zero preemption budget lets either writer finish
// first without interruption.
func TestBound(t *testing.T) {
	for _, native := range []bool{false, true} {
		var paths []string
		o := Options{Exhaustive: true, Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
		o.PreemptionBound = new(0)
		var stats Stats
		if native {
			stats = Test(t, func(s *Scenario) { s.Group("worker", 2, func(a *Actor) { a.Step("write") }) }, o)
		} else {
			stats = twoWriters().Search(t, o)
		}
		if stats.Complete || !slices.Equal(paths, []string{"0,0,1,1", "1,1,0,0"}) {
			t.Fatal(stats, paths)
		}
	}
}

// TestTimeBound checks that reaching the time budget marks the search
// incomplete.
func TestTimeBound(t *testing.T) {
	o := Options{TimeLimit: time.Nanosecond}
	m := twoWriters()
	m.Check = func(s [2]int) error { time.Sleep(time.Millisecond); return nil }
	if m.Search(t, o).Complete {
		t.Fatal("ignored time limit")
	}
}

// TestResumeCheckpoint resumes one run at a time and compares the accumulated
// coverage with a single search.
func TestResumeCheckpoint(t *testing.T) {
	m := twoWriters()
	for _, full := range []bool{false, true} {
		var paths []string
		opts := Options{Exhaustive: full, Seed: 43, Coverage: true, Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
		want := m.Search(t, opts)
		original := paths
		paths = nil
		opts.MaxRuns = 1
		opts.Checkpoint = &Checkpoint{ID: "two:v1"}
		steps := 0
		for n := 0; !opts.Checkpoint.Done(); n++ {
			if n > 8 {
				t.Fatal("stuck")
			}
			stats := m.Search(t, opts)
			if stats.Runs != 1 {
				t.Fatal(stats)
			}
			steps += stats.Steps
			data, err := opts.Checkpoint.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			opts.Checkpoint = &Checkpoint{ID: "two:v1"}
			if err := opts.Checkpoint.UnmarshalBinary(data); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(paths, original) || steps != want.Steps {
			t.Fatal(paths, original, steps, want)
		}
		opts.Seed++
		if _, err := m.Explore(opts); err == nil {
			t.Fatal("accepted changed options")
		}
	}
}

// TestCheckpointRejectsReplay rejects both explicit and flag-based replay
// without changing the checkpoint.
func TestCheckpointRejectsReplay(t *testing.T) {
	previous := *replayFlag
	t.Cleanup(func() { *replayFlag = previous })
	m := twoWriters()
	cp := &Checkpoint{ID: "two:v1"}
	for _, tt := range []struct{ schedule, flag string }{{"0", ""}, {"", "0"}} {
		*replayFlag = tt.flag
		st, err := m.Explore(Options{Checkpoint: cp, Schedule: tt.schedule})
		if err == nil || !strings.Contains(err.Error(), "checkpoint") || st != (Stats{}) || cp.data.Version != 0 {
			t.Errorf("schedule %q, replay flag %q: %v, %v", tt.schedule, tt.flag, st, err)
		}
	}
}

// TestIterativePreemption checks that successive budgets explore the
// uninterrupted schedules first.
func TestIterativePreemption(t *testing.T) {
	m := twoWriters()
	var paths []string
	o := Options{Exhaustive: true, Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
	o.PreemptionBound = new(3)
	o.Iterative = true
	if stats := m.Search(t, o); !stats.Complete || stats.Runs != 12 || paths[0] != "0,0,1,1" {
		t.Fatal(stats, paths)
	}
}

// TestFailedCheckpoint checks that a failed search cannot be serialized.
func TestFailedCheckpoint(t *testing.T) {
	m := twoWriters()
	m.Terminal = func([2]int) error { return Deadlock(0) }
	o := Options{Checkpoint: &Checkpoint{ID: "v1"}}
	for range 2 {
		if st, err := m.Explore(o); err == nil || st.Complete {
			t.Fatal(st, err)
		}
	}
	if _, err := o.Checkpoint.MarshalBinary(); err == nil {
		t.Fatal("serialized a failed search")
	}
}

// TestPreemptionSubsumption checks that a cheaper visit can cover the same
// state with more preemptions remaining.
func TestPreemptionSubsumption(t *testing.T) {
	m := twoWriters()
	o := Options{PreemptionBound: new(3)}
	st := m.Search(t, o)
	// For a fixed last writer each nonzero count can occur with any
	// of the other writer's three counts. Extra switches add no state.
	if st.States != 12 || !st.Complete {
		t.Fatal(st)
	}
}

// TestAuto checks that a time limit can interrupt an automatically chosen plan.
func TestAuto(t *testing.T) {
	m := tableMachine()
	o := Options{Auto: true}
	if !strings.Contains(m.Explain(o), "compact") {
		t.Fatal(m.Explain(o))
	}
	o.TimeLimit = time.Nanosecond
	if st, err := m.Explore(o); err != nil || st.Complete {
		t.Fatal(st, err)
	}
	o.Checkpoint = &Checkpoint{ID: "test"}
	if strings.Contains(m.Explain(o), "compact") {
		t.Fatal("checkpoint with compact")
	}
}

// TestCoverageSites checks the labels and schedule selected by coverage-guided
// search.
func TestCoverageSites(t *testing.T) {
	m := twoWriters()
	var path string
	opts := Options{Coverage: true, MaxRuns: 1, Trace: func(p []Choice) {
		path = Schedule(p)
		for _, c := range p {
			if c.Label != "write" {
				t.Fatal(c)
			}
		}
	}}
	if st := m.Search(t, opts); st.Complete || path != "0,1,0,1" {
		t.Fatal(st, path)
	}
	m.Site = func(s [2]int, i int) string {
		if s[i] == 0 {
			return "first"
		}
		return "second"
	}
	if st := m.Search(t, opts); st.Complete || path != "0,0,1,1" {
		t.Fatal(st, path)
	}
}

package selectcase

import (
	"testing"

	"maps"

	"github.com/loov/schedtest"
)

type counts struct{ states, steps, paths, all int }

func checkCounts[S comparable](t *testing.T, m schedtest.Machine[S], want counts) {
	t.Helper()
	got, err := m.Explore(schedtest.Options{})
	if err != nil || !got.Complete || got.States != want.states || got.Steps != want.steps || got.Runs != want.paths {
		t.Fatal(got, err)
	}
	all, err := m.Explore(schedtest.Options{Exhaustive: true})
	if err != nil || !all.Complete || all.Runs != want.all {
		t.Fatal(all, err)
	}
}

func take[S comparable](t *testing.T, m schedtest.Machine[S], s S, i, v int) S {
	t.Helper()
	l, n := m.Offer(s, i)
	if v >= n {
		t.Fatal(i, v, l, n)
	}
	return m.Resume(s, schedtest.Choice{Actor: i, Label: l, Variant: v})
}

func choices[S comparable](t *testing.T, m schedtest.Machine[S], s S, i, want int) {
	t.Helper()
	if label, n := m.Offer(s, i); n != want {
		t.Fatalf("actor %d at %q offered %d choices, want %d", i, label, n, want)
	}
}

func TestChannelSchedules(t *testing.T) {
	t.Run("JobResult", func(t *testing.T) {
		m := JobResult_machineSSA()
		type result struct{ value, count, buffered int }
		checkOutcomes(t, m, func(s JobResult_worldSSA) result { return result{s.Shared.X0[0], s.Shared.X1, int(s.Channels.Ch0.N)} }, map[result]int{{-1, 1, 1}: 20, {7, 1, 0}: 19})
		checkCounts(t, m, counts{18, 32, 16, 39})
		a := take(t, m, m.Initial, 1, 0)
		choices(t, m, a, 1, 0)
		a = take(t, m, a, 2, 0)
		choices(t, m, a, 2, 1)
	})
	t.Run("QueuedResult", func(t *testing.T) {
		m := QueuedResult_machineSSA()
		type result struct{ got, unread, buffered int }
		outcome := func(s QueuedResult_worldSSA) result { return result{s.Shared.X0, s.Shared.X1, int(s.Channels.Ch0.N)} }
		checkOutcomes(t, m, outcome, map[result]int{{-1, 1, 1}: 20, {7, 0, 0}: 4, {7, 1, 0}: 15})
		replayOutcome(t, m, outcome, "0,2,0,1,1", result{-1, 1, 1})
		replayOutcome(t, m, outcome, "0,2,1,1,0", result{7, 1, 0})
		replayOutcome(t, m, outcome, "0,1,1.1,0,2", result{7, 0, 0})
		checkCounts(t, m, counts{20, 33, 16, 39})
		a := take(t, m, m.Initial, 0, 0)
		choices(t, m, a, 0, 0)
	})
	t.Run("Stream", func(t *testing.T) {
		m := Stream_machineSSA()
		checkOutcomes(t, m, func(s Stream_worldSSA) int { return s.Shared.X0 }, map[int]int{123: 122})
		checkCounts(t, m, counts{22, 34, 13, 122})
		a := take(t, m, m.Initial, 1, 0)
		choices(t, m, a, 1, 0)
		a = take(t, m, a, 0, 0)
		// With the consumer waiting, the model can put the first
		// item in the buffer or commit a handoff immediately.
		choices(t, m, a, 0, 2)
		buffer := take(t, m, a, 0, 0)
		direct := take(t, m, a, 0, 1)
		choices(t, m, buffer, 0, 0)
		choices(t, m, direct, 0, 1)
		// Taking the buffered value can also unblock the next send
		// and refill the slot as part of the same transfer.
		choices(t, m, buffer, 1, 2)
		drain := take(t, m, buffer, 1, 0)
		refill := take(t, m, buffer, 1, 1)
		choices(t, m, drain, 0, 2)
		choices(t, m, refill, 0, 1)
		choices(t, m, direct, 1, 1)
	})
}

// Count complete schedules, including distinct paths to the same state.
func checkOutcomes[S, O comparable](t *testing.T, m schedtest.Machine[S], project func(S) O, want map[O]int) {
	t.Helper()
	got := make(map[O]int)
	var walk func(S, int)
	walk = func(s S, depth int) {
		if depth > 16 {
			t.Fatal("channel schedule exceeds bound")
		}
		done := true
		for i := range m.Actors {
			label, n := m.Offer(s, i)
			for v := range n {
				done = false
				next := m.Resume(s, schedtest.Choice{Actor: i, Label: label, Variant: v})
				if err := m.Check(next); err != nil {
					t.Fatal(err)
				}
				walk(next, depth+1)
			}
		}
		if done {
			if m.Terminal != nil {
				if err := m.Terminal(s); err != nil {
					t.Fatal(err)
				}
			}
			got[project(s)]++
		}
	}
	walk(m.Initial, 0)
	if !maps.Equal(got, want) {
		t.Fatalf("outcomes %v, want %v", got, want)
	}
}

func replayOutcome[S, O comparable](t *testing.T, m schedtest.Machine[S], project func(S) O, schedule string, want O) {
	t.Helper()
	last := m.Initial
	check := m.Check
	m.Check = func(s S) error {
		last = s
		return check(s)
	}
	if _, err := m.Explore(schedtest.Options{Schedule: schedule}); err != nil {
		t.Fatal(schedule, err)
	}
	for i := range m.Actors {
		if _, n := m.Offer(last, i); n != 0 {
			t.Fatalf("schedule %s ends before actor %d finishes", schedule, i)
		}
	}
	if got := project(last); got != want {
		t.Fatalf("schedule %s gives %+v, want %+v", schedule, got, want)
	}
}

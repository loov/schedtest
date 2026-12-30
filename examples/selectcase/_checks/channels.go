package selectcase

import (
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/baseline"
)

type counts struct{ states, steps, paths, all int }

func checkCounts[S comparable](t *testing.T, m st.Machine[S], want counts) {
	t.Helper()
	got, err := m.Explore(st.Options{})
	if err != nil || !got.Complete || got.States != want.states || got.Steps != want.steps || got.Runs != want.paths {
		t.Fatal(got, err)
	}
	all, err := m.Explore(st.Options{Exhaustive: true})
	if err != nil || !all.Complete || all.Runs != want.all {
		t.Fatal(all, err)
	}
}

func take[S comparable](t *testing.T, m st.Machine[S], s S, i, v int) S {
	t.Helper()
	l, n := m.Offer(s, i)
	if v >= n {
		t.Fatal(i, v, l, n)
	}
	return m.Resume(s, st.Choice{Actor: i, Label: l, Variant: v})
}

func choices[S comparable](t *testing.T, m st.Machine[S], s S, i, want int) {
	t.Helper()
	if label, n := m.Offer(s, i); n != want {
		t.Fatalf("actor %d at %q offered %d choices, want %d", i, label, n, want)
	}
}

func TestChannelSchedules(t *testing.T) {
	t.Run("JobResult", func(t *testing.T) {
		p := newJobResult().Machine
		checkCounts(t, p, counts{23, 43, 22, 90})
		// The saved plan separates entry and close. A waiter who
		// enters in the gap cannot observe cancellation yet.
		s := take(t, p, p.Initial, 1, 0)
		choices(t, p, s, 1, 1)
		s = take(t, p, s, 2, 0)
		choices(t, p, s, 2, 0)
		s = take(t, p, s, 1, 0)
		choices(t, p, s, 2, 1)
		m, err := (st.ModelConfig{}).Compile(JobResult)
		if err != nil {
			t.Fatal(err)
		}
		baseline.Diverge(t, p, m, baseline.Difference{Path: []st.Choice{{Actor: 1}}, Actor: 1, Plan: 1, Model: 0})
		checkCounts(t, m, counts{18, 32, 16, 39})
		a := take(t, m, m.Initial, 1, 0)
		choices(t, m, a, 1, 0)
		a = take(t, m, a, 2, 0)
		choices(t, m, a, 2, 1)
	})
	t.Run("QueuedResult", func(t *testing.T) {
		p := newQueuedResult().Machine
		checkCounts(t, p, counts{36, 67, 34, 156})
		s := take(t, p, p.Initial, 0, 0)
		choices(t, p, s, 0, 1)
		s = take(t, p, s, 0, 0)
		choices(t, p, s, 0, 0)
		if s.World.results.Slots[0].Rank == 0 || s.World.cancel.Slots[0].Rank == 0 {
			t.Fatal(s)
		}
		m, err := (st.ModelConfig{}).Compile(QueuedResult)
		if err != nil {
			t.Fatal(err)
		}
		baseline.Diverge(t, p, m, baseline.Difference{Path: []st.Choice{{Actor: 0}}, Actor: 0, Plan: 1, Model: 0})
		checkCounts(t, m, counts{20, 33, 16, 39})
		a := take(t, m, m.Initial, 0, 0)
		choices(t, m, a, 0, 0)
	})
	t.Run("Stream", func(t *testing.T) {
		p := newStream().Machine
		checkCounts(t, p, counts{37, 57, 21, 270})
		s := take(t, p, p.Initial, 1, 0)
		choices(t, p, s, 1, 1)
		s = take(t, p, s, 0, 0)
		choices(t, p, s, 0, 1)
		m, err := (st.ModelConfig{}).Compile(Stream)
		if err != nil {
			t.Fatal(err)
		}
		baseline.Diverge(t, p, m, baseline.Difference{Path: []st.Choice{{Actor: 1}}, Actor: 1, Plan: 1, Model: 0})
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

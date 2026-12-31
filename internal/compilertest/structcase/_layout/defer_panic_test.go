package structcase

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func TestDeferPanic(t *testing.T) {
	checkDeferPanic(t, snapshot_DeferPanic_machineSSA, func(s snapshot_DeferPanic_worldSSA) int { return s.Shared.X0 })
}

func deferPaths(yield func([]schedtest.Choice, int) bool) {
	for exit := range 4 {
		deltas := 2
		if exit == 3 {
			deltas = 1
		}
		for value := range 2 {
			for delta := range deltas {
				path := []schedtest.Choice{
					{Label: "caller"},
					{Label: "exit", Variant: exit},
					{Label: "value", Variant: value},
				}
				if exit != 3 {
					path = append(path, schedtest.Choice{Label: "delta", Variant: delta})
				}
				path = append(path, schedtest.Choice{Label: "finish"})
				want := 0
				if exit == 0 {
					want = 2 * (7 + value + delta)
				}
				if !yield(path, want) {
					return
				}
			}
		}
	}
}

func outcome[S comparable](t *testing.T, m schedtest.Machine[S], path []schedtest.Choice) error {
	t.Helper()
	_, err := m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
	if path[1].Variant == 0 {
		if err != nil {
			t.Fatal(path, err)
		}
		return nil
	}
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !slices.Equal(f.Path, path) {
		t.Fatal(path, err)
	}
	if _, ok := errors.AsType[schedtest.ModelPanic](f.Cause); !ok {
		t.Fatal(path, f.Cause)
	}
	return f.Cause
}

func checkDeferPanic[S comparable](t *testing.T, fixed func() schedtest.Machine[S], result func(S) int) {
	t.Helper()
	t.Run("compiled", func(t *testing.T) {
		m := fixed()
		_, err := m.Explore(schedtest.Options{})
		if _, ok := errors.AsType[schedtest.ModelPanic](err); !ok {
			t.Fatal("search missed panic", err)
		}
		variants := map[string]int{"caller": 1, "exit": 4, "value": 2, "delta": 2, "finish": 1}
		for path, want := range deferPaths {
			fault := outcome(t, m, path)
			s := m.Initial
			for _, c := range path {
				label, count := m.Offer(s, 0)
				if label != c.Label || count != variants[c.Label] || result(s) != 0 || m.Check(s) != nil {
					t.Fatal(path, c, label, count, s)
				}
				next := m.Resume(s, c)
				if m.Resume(s, c) != next {
					t.Fatal("resume changed saved state", path, c)
				}
				s = next
			}
			if _, n := m.Offer(s, 0); n != 0 || result(s) != want || m.Check(s) != fault {
				t.Fatal(path, s, want, fault)
			}
		}
	})
	t.Run("compare", func(t *testing.T) {
		f := fixed()
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelReference}} {
			m, err := schedtest.ManagedFixture(cfg, DeferPanic)
			if err != nil {
				t.Fatal(err)
			}
			for path := range deferPaths {
				// Compare the original panic payload as well as its source site.
				if got, want := outcome(t, f, path), outcome(t, m, path); got != want {
					t.Fatal(path, got, want)
				}
			}
		}
	})
}

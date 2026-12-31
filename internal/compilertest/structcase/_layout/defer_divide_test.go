package structcase

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

type divideOutcome struct {
	path  []schedtest.Choice
	fault error
}

func TestDeferredDivide(t *testing.T) {
	checkDeferredDivide(t, snapshot_DeferredDivide_machineSSA)
}

// Either actor can park first. Follow every prefix through the handoff,
// including the two ordinary returns through the same cleanup code.
func divideOutcomes[S comparable](t *testing.T, m schedtest.Machine[S]) []divideOutcome {
	t.Helper()
	var outcomes []divideOutcome
	var visit func(S, []schedtest.Choice)
	visit = func(s S, path []schedtest.Choice) {
		fault := m.Check(s)
		if fault == nil {
			leaf := true
			for id := range m.Actors {
				label, n := m.Offer(s, id)
				for variant := range n {
					leaf = false
					c := schedtest.Choice{Actor: id, Label: label, Variant: variant}
					visit(m.Resume(s, c), append(path, c))
				}
			}
			if !leaf {
				return
			}
			if m.Terminal != nil && m.Terminal(s) != nil {
				t.Fatal("deadlock", path)
			}
		} else {
			if _, ok := errors.AsType[schedtest.ModelPanic](fault); !ok || path[len(path)-1].Label != "last" {
				t.Fatal("unexpected fault", path, fault)
			}
			_, err := m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || f.Cause != fault || !slices.Equal(f.Path, path) {
				t.Fatal("replay", path, fault, err)
			}
		}
		outcomes = append(outcomes, divideOutcome{slices.Clone(path), fault})
	}
	visit(m.Initial, nil)
	return outcomes
}

func checkDeferredDivide[S comparable](t *testing.T, fixed func() schedtest.Machine[S]) {
	t.Helper()
	t.Run("compiled", func(t *testing.T) {
		counts := map[error]int{}
		for _, out := range divideOutcomes(t, fixed()) {
			counts[out.fault]++
		}
		// The runtime panic type is identical, but the two operations
		// have distinct source positions.
		if counts[nil] != 18 || len(counts) != 3 {
			t.Fatal(counts)
		}
		for fault, n := range counts {
			if fault != nil && n != 9 {
				t.Fatal(counts)
			}
		}
	})
	t.Run("compare", func(t *testing.T) {
		got := divideOutcomes(t, fixed())
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
			m, err := schedtest.ManagedFixture(cfg, DeferredDivide)
			if err != nil {
				t.Fatal(err)
			}
			want := divideOutcomes(t, m)
			if len(got) != len(want) {
				t.Fatal("paths", len(got), len(want))
			}
			for i, out := range got {
				if !slices.Equal(out.path, want[i].path) || out.fault != want[i].fault {
					t.Fatalf("got %#v, want %#v", out, want[i])
				}
			}
		}
	})
}

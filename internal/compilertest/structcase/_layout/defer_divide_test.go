package structcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

type divideOutcome struct {
	path  []st.Choice
	fault error
}

func TestDeferredDivide(t *testing.T) {
	t.Run("inline", func(t *testing.T) { checkDeferredDivide(t, fixed_DeferredDivide_machineSSA) })
	t.Run("frame", func(t *testing.T) { checkDeferredDivide(t, frame_DeferredDivide_machineSSA) })
}

// Either actor can park first. Follow every prefix through the handoff,
// including the two ordinary returns through the same cleanup code.
func divideOutcomes[S comparable](t *testing.T, m st.Machine[S]) []divideOutcome {
	t.Helper()
	var outcomes []divideOutcome
	var visit func(S, []st.Choice)
	visit = func(s S, path []st.Choice) {
		fault := m.Check(s)
		if fault == nil {
			leaf := true
			for id := range m.Actors {
				label, n := m.Offer(s, id)
				for variant := range n {
					leaf = false
					c := st.Choice{Actor: id, Label: label, Variant: variant}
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
			if _, ok := errors.AsType[st.ModelPanic](fault); !ok || path[len(path)-1].Label != "last" {
				t.Fatal("unexpected fault", path, fault)
			}
			_, err := m.Explore(st.Options{Schedule: st.Schedule(path)})
			f, ok := errors.AsType[*st.Failure](err)
			if !ok || f.Cause != fault || !slices.Equal(f.Path, path) {
				t.Fatal("replay", path, fault, err)
			}
		}
		outcomes = append(outcomes, divideOutcome{slices.Clone(path), fault})
	}
	visit(m.Initial, nil)
	return outcomes
}

func checkDeferredDivide[S comparable](t *testing.T, fixed func() st.Machine[S]) {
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
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
			m, err := st.ManagedFixture(cfg, DeferredDivide)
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

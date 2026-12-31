package mutex

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// A helper hides the read that prevents the actor from starting early.
// Moving the reader first would remove a terminal state.
func readForEntry(p *int) int { return *p }

func ReadBeforeLock(s *schedtest.Scenario) {
	var mu sync.Mutex
	var x, seen int
	s.Go("reader", func(*schedtest.Actor) {
		v := readForEntry(&x)
		mu.Lock()
		seen += v
		mu.Unlock()
	})
	s.Go("writer", func(*schedtest.Actor) { x = 1 })
}

func TestCompiledEntry(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		opts := schedtest.Options{Reduction: schedtest.ReductionEntry, Verify: true}
		for _, tc := range []struct {
			setup  func(*schedtest.Scenario)
			reduce bool
		}{
			{Reset, true},
			{ReadBeforeLock, false},
			{Counter, false}, // invariant
		} {
			m, err := schedtest.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			full := m.Search(t, schedtest.Options{})
			reduced := m.Search(t, opts)
			if tc.reduce {
				if reduced.States >= full.States || reduced.Steps >= full.Steps {
					t.Fatal(full, reduced)
				}
				// Replacing Terminal selects the ModelState view without
				// changing the proof about intermediate steps.
				terminal := m.Terminal
				m.Terminal = func(s schedtest.ModelState) error { return terminal(s) }
				if got := m.Search(t, opts); got != reduced {
					t.Fatal(got, reduced)
				}
			} else if reduced != full {
				t.Fatal(full, reduced)
			}
		}

		m, err := schedtest.Compile(Reset)
		if err != nil {
			t.Fatal(err)
		}
		// An actor may have already entered in a changed initial state.
		started := m
		started.Initial = m.Resume(m.Initial, schedtest.Choice{Actor: 0})
		if got, want := started.Search(t, opts), started.Search(t, schedtest.Options{}); got != want {
			t.Fatal(got, want)
		}
		// Editing Check can expose the entry order. The model state
		// view must keep the original Check callable even without an
		// invariant in the generated machine.
		check := m.Check
		m.Check = func(s schedtest.ModelState) error { return check(s) }
		if got, want := m.Search(t, opts), m.Search(t, schedtest.Options{}); got != want {
			t.Fatal(got, want)
		}
	})
}

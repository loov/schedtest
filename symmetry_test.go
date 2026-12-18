package schedtest

import (
	"errors"
	"testing"
)

// turns passes a turn between two interchangeable actors. Each actor runs
// once, only on its turn, and gives the turn to the other.
type turns struct {
	Turn int
	Done [2]bool
}

// turnMachine starts with actor 1's turn, so the first unstarted actor
// cannot run until the second one has.
func turnMachine() Machine[turns] {
	m := Machine[turns]{
		Actors:  2,
		Initial: turns{Turn: 1},
		Offer: func(s turns, i int) (string, int) {
			if s.Done[i] || s.Turn != i {
				return "", 0
			}
			return "go", 1
		},
		Resume: func(s turns, c Choice) turns {
			s.Done[c.Actor] = true
			s.Turn = 1 - c.Actor
			return s
		},
		Unstarted: func(s turns, i int) bool { return !s.Done[i] },
		Terminal: func(s turns) error {
			if !s.Done[0] || !s.Done[1] {
				return errors.New("deadlock")
			}
			return nil
		},
	}
	return m.Interchangeable(0, 2)
}

// TestRepresentativeLeaf checks that an enabled actor skipped by symmetry
// still keeps the state from being reported as a deadlock.
func TestRepresentativeLeaf(t *testing.T) {
	m := turnMachine()
	for _, opts := range []Options{{}, {Symmetry: true}} {
		if st, err := m.Explore(opts); err != nil || st.Runs != 1 {
			t.Fatalf("symmetry %v: %v %v", opts.Symmetry, st, err)
		}
	}
}

// TestRepresentativeDisabledPeer checks that symmetry does not hold back an
// actor behind an earlier unstarted peer that cannot run.
func TestRepresentativeDisabledPeer(t *testing.T) {
	m := turnMachine()
	m.Check = func(s turns) error {
		if s.Done[0] && s.Done[1] {
			return errors.New("both ran")
		}
		return nil
	}
	if _, err := m.Explore(Options{Symmetry: true}); err == nil {
		t.Fatal("missed the only schedule")
	}
}

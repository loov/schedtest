package search

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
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
	m.bind.Untested = true // the actors differ, but this is about the leaf
	for _, opts := range []Options{{}, {Symmetry: true}} {
		if st, err := m.Explore(opts); err != nil || st.Runs != 1 {
			t.Fatalf("symmetry %v: %v %v", opts.Symmetry, st, err)
		}
	}
	// No state fails, so only following the swaps shows the difference.
	m.bind.Untested = false
	if st, err := m.Explore(Options{Symmetry: true}); err != nil || !strings.Contains(st.SymmetryDropped, "swapping actors 0 and 1") {
		t.Errorf("%+v %v", st, err)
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

// TestInterchangeableReason checks that the explanation names every group
// declared without a canonical key.
func TestInterchangeableReason(t *testing.T) {
	m := Machine[[4]int]{
		Actors:    4,
		Offer:     func([4]int, int) (string, int) { return "", 0 },
		Resume:    func(s [4]int, _ Choice) [4]int { return s },
		Unstarted: func(s [4]int, i int) bool { return s[i] == 0 },
	}
	m = m.Interchangeable(0, 2).Interchangeable(2, 2)
	if got, want := m.bind.SymmetryReason, "actors 0..1, 2..3 use registration order on first entry"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestInterchangeablePanics checks that each invalid declaration names its
// cause.
func TestInterchangeablePanics(t *testing.T) {
	base := turnMachine()
	for _, tc := range []struct {
		name  string
		edit  func(*Machine[turns])
		first int
		count int
		want  string
	}{
		{"unstarted", func(m *Machine[turns]) { m.Unstarted = nil }, 0, 2, "requires Unstarted"},
		{"offer", func(m *Machine[turns]) { m.Offer = nil }, 0, 2, "requires Offer"},
		{"single", nil, 0, 1, "at least 2"},
		{"range", nil, 1, 2, "outside 0..1"},
		{"negative", nil, -1, 2, "outside 0..1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := base
			if tc.edit != nil {
				tc.edit(&m)
			}
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), tc.want) {
					t.Fatalf("panic %v, want %q", r, tc.want)
				}
			}()
			m.Interchangeable(tc.first, tc.count)
		})
	}
}

// Terminal states have the same clock offer even if their callbacks
// use different nonpositive values to disable the clock.
func TestSymmetryDisabledClock(t *testing.T) {
	m := Machine[int]{
		Actors: 1,
		Offer: func(s, _ int) (string, int) {
			if s == 0 {
				return "choose", 2
			}
			return "", 0
		},
		Resume:    func(s int, c Choice) int { return c.Variant + 1 },
		Canonical: func(s int) int { return min(s, 1) },
		Delay:     func(s int) time.Duration { return time.Duration(min(0, 1-s)) },
	}
	for _, verify := range []bool{false, true} {
		st, err := m.Explore(Options{Symmetry: true, Verify: verify})
		if err != nil || st.SymmetryDropped != "" || !st.Complete {
			t.Errorf("Verify=%v: %+v, %v", verify, st, err)
		}
	}
}

// TestInterchangeableDelay checks that verification rejects a group whose
// clock step depends on which actor moved first.
func TestInterchangeableDelay(t *testing.T) {
	m := Machine[[3]int]{
		Actors: 2,
		Offer: func(s [3]int, i int) (string, int) {
			if s[i] < 1 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s [3]int, c Choice) [3]int {
			if c.Actor < 0 {
				s[2] = 1
			} else {
				s[c.Actor]++
			}
			return s
		},
		Delay: func(s [3]int) time.Duration {
			if s[0] == 1 && s[1] == 0 && s[2] == 0 {
				return time.Millisecond
			}
			return 0
		},
		Unstarted: func(s [3]int, i int) bool { return s[i] == 0 },
	}
	m = m.Interchangeable(0, 2)
	_, err := m.Explore(Options{Symmetry: true, Verify: true})
	if err == nil || !strings.Contains(err.Error(), "swapping actors 0 and 1 changes clock") {
		t.Fatal(err)
	}
	m.Delay = func(s [3]int) time.Duration { return -time.Duration(s[0]) }
	for _, verify := range []bool{false, true} {
		st, err := m.Explore(Options{Symmetry: true, Verify: verify})
		if err != nil || st.SymmetryDropped != "" || !st.Complete {
			t.Errorf("Verify=%v: %+v, %v", verify, st, err)
		}
	}
}

// TestRepresentativeSkipsEnabled checks the leaf rule with a hand-written
// Representative that skips the only enabled actor. Both the walk and the
// compact search must treat the state as an inner node, not a deadlock.
func TestRepresentativeSkipsEnabled(t *testing.T) {
	type state struct{ Done int }
	offer := func(s *state, i int) (string, int) {
		if s.Done != 0 {
			return "", 0
		}
		return "go", 1
	}
	m := Machine[state]{
		Actors:         1,
		Offer:          func(s state, i int) (string, int) { return offer(&s, i) },
		Resume:         func(s state, c Choice) state { s.Done = 1; return s },
		Canonical:      func(s state) state { return s },
		Representative: func(state, int) bool { return false },
		Terminal: func(s state) error {
			if s.Done == 0 {
				return errors.New("deadlock")
			}
			return nil
		},
		Mutation: &Mutation[state]{
			Bind:   func(j *Journal, s *state) { TrackPart(j, &s.Done) },
			Offer:  offer,
			Access: func(*state, int) Access { return Access{} },
			Apply:  func(s *state, c Choice) { s.Done = 1 },
		},
	}
	m.bind.Untested = true // the test would notice the missing step
	for _, o := range []Options{{Symmetry: true}, {Symmetry: true, Compact: true}} {
		if st, err := m.Explore(o); err != nil || st.Runs != 0 {
			t.Errorf("compact %v: %v %v", o.Compact, st, err)
		}
	}
}

// A declaration may suppress an unstarted peer, but cannot justify
// suppressing every actor, or an actor outside the group.
func TestInterchangeableRepresentative(t *testing.T) {
	for _, where := range []string{"before", "after", "valid"} {
		m := twoWriters()
		m.Unstarted = func(s [2]int, i int) bool { return s[i] == 0 }
		omit := func([2]int, int) bool { return false }
		if where == "before" {
			m.Representative = omit
		}
		m = m.Interchangeable(0, 2)
		if where == "after" {
			m.Representative = omit
		}
		st, err := m.Explore(Options{Symmetry: true})
		if err != nil || !st.Complete || st.Runs == 0 || (st.SymmetryDropped == "") != (where == "valid") {
			t.Errorf("%s: %+v %v", where, st, err)
		}
		_, err = m.Explore(Options{Symmetry: true, Verify: true})
		if (err == nil) != (where == "valid") {
			t.Errorf("verify %s: %v", where, err)
		}
	}
}
func TestInterchangeableUnrelatedActor(t *testing.T) {
	m := Machine[int]{
		Actors: 3,
		Offer: func(s, i int) (string, int) {
			if s&(1<<i) == 0 {
				return "step", 1
			}
			return "", 0
		},
		Resume:         func(s int, c Choice) int { return s | (1 << c.Actor) },
		Unstarted:      func(s, i int) bool { return s&(1<<i) == 0 },
		Representative: func(s, i int) bool { return i != 2 },
	}.Interchangeable(0, 2)
	if st, err := m.Explore(Options{Symmetry: true}); err != nil || !st.Complete || st.SymmetryDropped == "" {
		t.Fatal(st, err)
	}
}
func TestInterchangeableCustomReason(t *testing.T) {
	m := twoWriters()
	m.Unstarted = func(s [2]int, i int) bool { return s[i] == 0 }
	m.Canonical = func(s [2]int) [2]int { return s }
	m.bind.Exchange = []ActorRange{{0, 2}}
	custom := exchangeReason(m.bind.Exchange)
	m.bind.SymmetryReason = custom
	m = m.Interchangeable(0, 2)
	if m.bind.SymmetryReason != custom {
		t.Errorf("replaced existing explanation: %q", m.bind.SymmetryReason)
	}
}
func TestDPORInterchangeable(t *testing.T) {
	m := twoWriters()
	m.Unstarted = func(s [2]int, i int) bool { return s[i] == 0 }
	m = m.Interchangeable(0, 2)
	m.Access = func([2]int, int) Access { return Access{Unknown: true} }
	m.Representative = func([2]int, int) bool { panic("DPOR does not use Representative") }
	for _, verify := range []bool{false, true} {
		opts := Options{Reduction: ReductionDPOR, Symmetry: true, Verify: verify}
		if mode := m.Explain(opts); !strings.Contains(mode, "canonical") || strings.Contains(mode, "registration order") {
			t.Error(mode)
		}
		if st, err := m.Explore(opts); err != nil || !st.Complete || st.SymmetryDropped != "" {
			t.Errorf("verify %t: %+v %v", verify, st, err)
		}
	}
}

package schedtest

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestVerifyReductions catches a missing dependency between actors that
// overwrite the same value.
func TestVerifyReductions(t *testing.T) {
	// state records which actors finished and which wrote last.
	type state struct{ Done, Last int }
	m := Machine[state]{
		Actors: 2,
		Offer: func(s state, i int) (string, int) {
			if s.Done&(1<<i) == 0 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s state, c Choice) state { return state{s.Done | 1<<c.Actor, c.Actor} },
		Access: func(s state, i int) Access { return Access{} },
	}
	if _, err := m.Explore(Options{Verify: true}); err == nil || !strings.Contains(err.Error(), "partial order") {
		t.Fatal(err)
	}
	m.Access = func(s state, i int) Access { return Access{Write: 1} }
	if st, err := m.Explore(Options{Verify: true}); err != nil || !st.Complete {
		t.Fatal(st, err)
	}
	m.Check = func(s state) error {
		if s.Done == 3 && s.Last == 0 {
			return Violation("lost order")
		}
		return nil
	}
	m.Access = func(s state, i int) Access { return Access{} }
	if _, err := m.Explore(Options{Verify: true}); err == nil || !strings.Contains(err.Error(), "lost order") {
		t.Fatal(err)
	}
}

// TestVerifyDistinctFailure checks that verification reports a different
// failure found by the reference search.
func TestVerifyDistinctFailure(t *testing.T) {
	m := tableMachine()
	m.Check = func(s tableState) error { return Violation("check") }
	m.Mutation.Apply = func(*tableState, Choice) { panic("other") }
	if _, err := m.Explore(Options{Verify: true}); err == nil || !strings.Contains(err.Error(), "other") {
		t.Fatal(err)
	}
}

// TestDynamicOrder checks that pruning independent steps preserves reachable
// states as dependencies change.
func TestDynamicOrder(t *testing.T) {
	m := twoWriters()
	full := m.Search(t, Options{})
	reduced := m.Search(t, Options{Reduction: ReductionDynamicOrder, Verify: true})
	if reduced.Steps >= full.Steps || reduced.States != full.States {
		t.Fatal(full, reduced)
	}
	// A dependency appears only on the second operation.
	m.Resume = func(s [2]int, c Choice) [2]int {
		if c.Actor == 1 && s[1] == 1 && s[0] == 1 {
			s[0] = 2
		}
		s[c.Actor]++
		return s
	}
	m.Search(t, Options{Reduction: ReductionDynamicOrder, Verify: true})
}

// FuzzReductions generates small value machines directly so each actor can
// change which cell it reads on its second step.
func FuzzReductions(f *testing.F) {
	f.Add(uint32(0))
	f.Add(uint32(0x134257))
	f.Add(uint32(0xffffff))
	f.Fuzz(func(t *testing.T, code uint32) {
		// state holds three actors' instruction positions and four shared cells.
		type state struct {
			PC   [3]uint8
			Data [4]uint8
		}
		operands := func(s state, i int) (uint32, uint32) {
			op := code >> (4 * (2*i + int(s.PC[i])))
			return op & 3, op >> 2 & 3
		}
		m := Machine[state]{
			Actors: 3,
			Offer: func(s state, i int) (string, int) {
				if s.PC[i] < 2 {
					return "update", 1
				}
				return "", 0
			},
			Resume: func(s state, c Choice) state {
				i := c.Actor
				r, w := operands(s, i)
				s.Data[w] = s.Data[r] + uint8(i+1)
				s.PC[i]++
				return s
			},
			Access: func(s state, i int) Access {
				if s.PC[i] == 2 {
					return Access{}
				}
				r, w := operands(s, i)
				return Access{Read: 1 << r, Write: 1 << w}
			},
		}
		if _, err := m.Explore(Options{Verify: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(Options{Verify: true, Reduction: ReductionDPOR}); err != nil {
			t.Fatal(err)
		}
		for _, opts := range []Options{{}, {Reduction: ReductionPartialOrder}, {Reduction: ReductionDynamicOrder}, {Reduction: ReductionDPOR}} {
			run := func() []string {
				var paths []string
				opts.Trace = func(p []Choice) { paths = append(paths, Schedule(p)) }
				if st, err := m.Explore(opts); err != nil || !st.Complete {
					t.Fatal(st, err)
				}
				return paths
			}
			if !slices.Equal(run(), run()) {
				t.Fatal("nondeterministic traversal")
			}
		}
	})
}

// TestBacktracking checks that independent steps need only one order and
// conflicts create backtracking points.
func TestBacktracking(t *testing.T) {
	m := twoWriters()
	m.Access = func(s [2]int, i int) Access { return Access{Write: 1 << i} }
	if st := m.Search(t, Options{Verify: true, Reduction: ReductionDPOR}); st.Steps != 4 || st.Runs != 1 {
		t.Fatal(st)
	}
	// Actor 1's second operation is the first one to conflict.
	m.Resume = func(s [2]int, c Choice) [2]int {
		if c.Actor == 1 && s[1] == 1 && s[0] == 0 {
			s[0] = 3
		}
		s[c.Actor]++
		return s
	}
	m.Access = func(s [2]int, i int) Access {
		if i == 1 && s[1] == 1 {
			return Access{Write: 3}
		}
		return Access{Write: 1 << i}
	}
	if st := m.Search(t, Options{Verify: true, Reduction: ReductionDPOR}); st.Runs < 2 {
		t.Fatal(st)
	}
}

// TestInterchangeable checks that symmetry saves steps for identical actors
// and rejects an invalid grouping.
func TestInterchangeable(t *testing.T) {
	m := twoWriters()
	m.Unstarted = func(s [2]int, i int) bool { return s[i] == 0 }
	m = m.Interchangeable(0, 2)
	full := m.Search(t, Options{})
	reduced := m.Search(t, Options{Symmetry: true, Verify: true})
	if reduced.Steps >= full.Steps {
		t.Fatal(full, reduced)
	}
	m.Offer = func(s [2]int, i int) (string, int) {
		if s[i] <= i {
			return "write", 1
		}
		return "", 0
	}
	if _, err := m.Explore(Options{Symmetry: true, Verify: true}); err == nil {
		t.Fatal("missed asymmetric actors")
	}
}

// TestVerifyOtherLane checks verification of workers that keep a pointer to
// each other's slot, which stops symmetry from swapping them.
func TestVerifyOtherLane(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		for id := range 2 {
			s.Go("worker", func(a *Actor) {
				p := &slots[1-id]
				a.Step("pause")
				*p = 1
			})
		}
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []Options{{Verify: true}, {Verify: true, Symmetry: true}} {
		if _, err := m.Explore(o); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// TestVerifyTwoBugs checks that a reduction is not blamed for reaching
// another bug first than the exhaustive search does, whatever error a
// check returns, and that a bug only the reduction has is still reported.
func TestVerifyTwoBugs(t *testing.T) {
	for _, bug := range []func(string) error{
		func(s string) error { return Violation(s) },
		errors.New,
		// Both bugs look alike.
		func(string) error { return Violation("bug") },
	} {
		m := Machine[[3]bool]{Actors: 3,
			Offer: func(s [3]bool, i int) (string, int) {
				if s[i] {
					return "", 0
				}
				return "write", 1
			},
			Resume: func(s [3]bool, c Choice) [3]bool { s[c.Actor] = true; return s },
			// Actors 0 and 2 conflict. After actor 0 runs, the other two are
			// independent, so DPOR tries one order and skips the first bug.
			Access: func(s [3]bool, i int) Access { return Access{Write: 1 << (i % 2)} },
			Check: func(s [3]bool) error {
				switch s {
				case [3]bool{true, false, true}:
					return bug("first bug")
				case [3]bool{false, true, false}:
					return bug("second bug")
				}
				return nil
			},
		}
		_, err := m.Explore(Options{Verify: true, Reduction: ReductionDPOR})
		if f, ok := err.(*Failure); !ok || f.Cause.Error() != bug("second bug").Error() {
			t.Error(err)
		}
		// This mutation runs actor 1 in place of actor 0.
		wrong := func(s *[3]bool, c Choice) { s[max(c.Actor, 1)] = true }
		m.Mutation = &Mutation[[3]bool]{
			Offer:  func(s *[3]bool, i int) (string, int) { return m.Offer(*s, i) },
			Access: func(*[3]bool, int) Access { return Access{Unknown: true} },
			Apply:  wrong,
			Bind: func(j *Journal, s *[3]bool) {
				for i := range s {
					TrackPart(j, &s[i])
				}
			},
		}
		_, err = m.Explore(Options{Verify: true, Compact: true})
		if err == nil || !strings.Contains(err.Error(), "different failure") {
			t.Errorf("accepted a wrong mutation: %v", err)
		}
	}
}

// TestVerifyReferenceLimit checks that verification does not blame a
// reduction when only the reference needs more than MaxSteps steps.
func TestVerifyReferenceLimit(t *testing.T) {
	// State 0 leads to 3 directly and through 1 and 2. The short way comes
	// first, so a merged search cuts the long one off at 3.
	m := Machine[int]{Actors: 1,
		Offer: func(s, _ int) (string, int) {
			switch s {
			case 0:
				return "way", 2
			case 6:
				return "", 0
			}
			return "step", 1
		},
		Resume: func(s int, c Choice) int {
			if s == 0 && c.Variant == 0 {
				return 3
			}
			return s + 1
		},
	}
	if _, err := m.Explore(Options{MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{MaxSteps: 4, Verify: true}); err == nil || !strings.Contains(err.Error(), "raise MaxSteps") {
		t.Error(err)
	}
	if _, err := m.Explore(Options{MaxSteps: 6, Verify: true}); err != nil {
		t.Error(err)
	}
}

// TestVerifyStepLimit checks that verification accepts a reduction that
// meets a path over MaxSteps before the violation that the exhaustive
// search found, but not a path that only the reduction has.
func TestVerifyStepLimit(t *testing.T) {
	// Actor 1 takes ten steps if it runs before actor 0. If it runs after,
	// it takes one that is independent of actor 2, so DPOR skips the bug.
	m := Machine[[3]int]{Actors: 3,
		Offer: func(s [3]int, i int) (string, int) {
			if s[i] == 0 || i == 1 && s[1] >= 2 && s[1] < 12 {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s [3]int, c Choice) [3]int {
			if c.Actor == 1 && s[0] == 0 && s[1] == 0 {
				s[1] = 1
			}
			s[c.Actor]++
			return s
		},
		Access: func(s [3]int, i int) Access {
			if i == 1 && s[0] == 0 {
				return Access{Read: 1, Write: 2}
			}
			return Access{Write: 1 << (i % 2)}
		},
		Check: func(s [3]int) error {
			if s == [3]int{1, 0, 1} {
				return Violation("bug")
			}
			return nil
		},
	}
	_, err := m.Explore(Options{Verify: true, Reduction: ReductionDPOR, MaxSteps: 5})
	if f, ok := err.(*Failure); !ok || f.Cause != pathLimit(5) {
		t.Error(err)
	}
	for name, offer := range map[string]func(*[3]int, int) (string, int){
		"unavailable step": func(*[3]int, int) (string, int) { return "step", 1 },
		"extra step": func(s *[3]int, i int) (string, int) {
			if *s == [3]int{1, 1, 1} {
				return "step", 1
			}
			return m.Offer(*s, i)
		},
	} {
		m.Mutation = &Mutation[[3]int]{
			Offer:  offer,
			Access: func(*[3]int, int) Access { return Access{Unknown: true} },
			Apply:  func(s *[3]int, c Choice) { *s = m.Resume(*s, c) },
			Bind: func(j *Journal, s *[3]int) {
				for i := range s {
					TrackPart(j, &s[i])
				}
			},
		}
		_, err = m.Explore(Options{Verify: true, Compact: true, MaxSteps: 3})
		if err == nil || !strings.Contains(err.Error(), "different failure") || !strings.Contains(err.Error(), "longer than 3") {
			t.Errorf("%s: accepted a wrong mutation: %v", name, err)
		}
	}
}

// TestVerifyReference checks that Verify refuses the runners that give every
// path states of its own. Two searches of one never reach equal states.
func TestVerifyReference(t *testing.T) {
	for _, mode := range []ModelMode{ModelOptimized, ModelReference, ModelCompare} {
		m, err := ModelConfig{Mode: mode}.Compile(func(s *Scenario) {
			s.Go("a", func(a *Actor) { a.Step("x") })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(Options{Verify: true})
		if refused := err != nil && strings.Contains(err.Error(), "merged states"); refused != (mode != ModelOptimized) || !refused && err != nil {
			t.Errorf("mode %d: %v", mode, err)
		}
	}
}

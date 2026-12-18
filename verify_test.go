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

// TestVerifyLaneError checks that verification reports a broken Lanes
// declaration as itself, not as a reduction that disagrees with the
// exhaustive search.
func TestVerifyLaneError(t *testing.T) {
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
		_, err := m.Explore(o)
		if _, ok := errors.AsType[laneError](err); !ok || strings.Contains(err.Error(), "exhaustive") {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

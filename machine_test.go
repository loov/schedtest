package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

// TestMachineLimits checks run limits, failure paths and termination on a
// repeated state.
func TestMachineLimits(t *testing.T) {
	m := Machine[int]{
		Actors: 1,
		Offer: func(n, i int) (string, int) {
			if n == 0 {
				return "pick", 2
			}
			return "", 0
		},
		Resume: func(n int, c Choice) int { return c.Variant + 1 },
	}
	for _, limit := range []int{1, 2} {
		stats := m.Search(t, Options{MaxRuns: limit, MaxSteps: 1})
		if stats.Runs != limit || stats.Complete != (limit == 2) {
			t.Fatal(stats)
		}
	}
	m.Check = func(n int) error {
		if n == 2 {
			return fmt.Errorf("two")
		}
		return nil
	}
	if _, err := m.Explore(Options{}); err == nil || !strings.Contains(err.Error(), "path 2: two\nsteps: 0:pick/1") {
		t.Fatal(err)
	}
	m.Check = nil
	m.Offer = func(n, i int) (string, int) { return "loop", 1 }
	stats := m.Search(t, Options{})
	if stats.States != 1 || stats.Steps != 2 || !stats.Complete {
		t.Fatal(stats)
	}
	if _, err := m.Explore(Options{MaxSteps: 1}); err == nil {
		t.Fatal("missing limit")
	}
}

// TestMachineRejectsSharedReferences rejects a pointer that would let one
// copied state change another.
func TestMachineRejectsSharedReferences(t *testing.T) {
	// state contains a pointer that a shallow copy would share.
	type state struct{ Pointer *int }
	m := Machine[state]{
		Actors: 1,
		Offer:  func(state, int) (string, int) { return "", 0 },
		Resume: func(s state, _ Choice) state { return s },
	}
	if _, err := m.Explore(Options{}); err == nil || !strings.Contains(err.Error(), "Pointer") {
		t.Fatal(err)
	}
}

// TestMachineFailingTrace checks the recorded path when a transition panics or
// a check fails.
func TestMachineFailingTrace(t *testing.T) {
	for _, panics := range []bool{false, true} {
		m := Machine[int]{
			Actors: 1,
			Offer: func(n, i int) (string, int) {
				if n == 0 {
					return "pick", 2
				}
				return "", 0
			},
			Resume: func(n int, c Choice) int {
				if panics && c.Variant == 1 {
					panic("bad pick")
				}
				return c.Variant + 1
			},
			Check: func(n int) error {
				if n == 2 {
					return fmt.Errorf("bad pick")
				}
				return nil
			},
		}
		var paths [][]Choice
		_, err := m.Explore(Options{Trace: func(p []Choice) { paths = append(paths, p) }})
		if err == nil || fmt.Sprint(paths) != "[[0:pick/0] [0:pick/1]]" {
			t.Fatal(paths, err)
		}
	}
}

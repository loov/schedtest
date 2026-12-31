package schedtest

import (
	"strings"
	"testing"
	"time"
)

// TestDPORStatesOnPanic checks that a panicking transition still reports
// the states reached before it.
func TestDPORStatesOnPanic(t *testing.T) {
	m := twoWriters()
	m.Access = func(s [2]int, i int) Access { return Access{Write: 1} }
	resume := m.Resume
	m.Resume = func(s [2]int, c Choice) [2]int {
		if s == [2]int{2, 1} {
			panic("boom")
		}
		return resume(s, c)
	}
	stats, err := m.Explore(Options{Reduction: ReductionDPOR})
	if err == nil || stats.States == 0 {
		t.Fatal(stats, err)
	}
}

// TestDynamicOrderClock checks that dynamic order does not probe a clock
// advance as if it were an actor step.
func TestDynamicOrderClock(t *testing.T) {
	// The actor writes twice. The clock fires once, independently.
	m := Machine[[2]int]{Actors: 1,
		Offer: func(s [2]int, i int) (string, int) {
			if i < 0 {
				t.Errorf("Offer for actor %d", i)
			}
			if s[0] < 2 {
				return "write", 1
			}
			return "", 0
		},
		Delay: func(s [2]int) time.Duration {
			if s[1] == 0 {
				return time.Second
			}
			return 0
		},
		Resume: func(s [2]int, c Choice) [2]int {
			if c.Actor < 0 {
				s[1]++
			} else {
				s[0]++
			}
			return s
		},
	}
	for _, opts := range []Options{{}, {Reduction: ReductionDynamicOrder}} {
		if stats, err := m.Explore(opts); err != nil || stats.States != 5 {
			t.Fatal(stats, err)
		}
	}
}

// TestDPORCycleAndClock checks DPOR on a toggling actor, which revisits
// states, and a clock that conflicts with it.
func TestDPORCycleAndClock(t *testing.T) {
	m := Machine[[2]int]{Actors: 1,
		Offer: func(s [2]int, i int) (string, int) { return "toggle", 1 },
		Delay: func(s [2]int) time.Duration {
			if s[1] < 2 {
				return time.Second
			}
			return 0
		},
		Resume: func(s [2]int, c Choice) [2]int {
			if c.Actor < 0 {
				s[1]++
			} else {
				s[0] ^= 1
			}
			return s
		},
		Access:      func([2]int, int) Access { return Access{Write: 1} },
		ClockAccess: func([2]int) Access { return Access{Read: 1, Write: 2} },
	}
	// Two toggle positions at each of three clock values. Returning to
	// the initial position does not add a sixth state to DPOR's count.
	if stats, err := m.Explore(Options{Reduction: ReductionDPOR}); err != nil || !stats.Complete || stats.States != 5 {
		t.Fatal(stats, err)
	}
	// The toggle must be able to run after the last clock advance.
	m.Check = func(s [2]int) error {
		if s == [2]int{1, 2} {
			return Violation("toggled at the end")
		}
		return nil
	}
	for _, opts := range []Options{{}, {Reduction: ReductionDPOR}} {
		if _, err := m.Explore(opts); err == nil || !strings.Contains(err.Error(), "toggled") {
			t.Fatal(opts.Reduction, err)
		}
	}
}

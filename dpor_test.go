package schedtest

import (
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

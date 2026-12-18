package schedtest

import (
	"testing"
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

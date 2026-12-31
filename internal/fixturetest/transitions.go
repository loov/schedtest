//go:build schedtest_ssa

package fixturetest

import (
	"testing"
	"unsafe"

	"github.com/loov/schedtest/machine"

	st "github.com/loov/schedtest"
)

func Transitions[S comparable](t *testing.T, initial func() (machine.Machine[S], error), want int) {
	m, err := initial()
	if err != nil {
		t.Fatal(err)
	}
	checkTransitions(t, m, want)
}

func checkTransitions[S comparable](t *testing.T, m machine.Machine[S], want int) {
	// Discover each source state once. Keep the table and queue out
	// of the measured pass, even on a merge or a terminal transition.
	states := []S{m.Initial}
	seen := map[S]bool{m.Initial: true}
	walk := func(discover bool) {
		steps := 0
		for i := 0; i < len(states); i++ {
			s := states[i]
			if m.Eventually != nil {
				m.Eventually(s)
			}
			for _, r := range m.Responses {
				r.When(s)
				r.Then(s)
			}
			step := func(choice st.Choice) {
				next := m.Resume(s, choice)
				if m.Check != nil {
					if err := m.Check(next); err != nil {
						t.Fatal(err)
					}
				}
				if discover && !seen[next] {
					seen[next] = true
					states = append(states, next)
				}
				steps++
			}
			for id := range m.Actors {
				label, n := m.Offer(s, id)
				for k := range n {
					step(st.Choice{Actor: id, Label: label, Variant: k})
				}
			}
			if m.Delay != nil {
				if d := m.Delay(s); d > 0 {
					step(st.Choice{Actor: -1, Delay: d})
				}
			}
		}
		if steps != want {
			t.Fatal(steps, "steps, want", want)
		}
	}
	walk(true)
	allocs := testing.AllocsPerRun(25, func() { walk(false) })
	t.Logf("%d bytes per snapshot, %d transitions, %g allocations per pass", unsafe.Sizeof(m.Initial), want, allocs)
	if allocs != 0 {
		t.Fatal("unexpected allocation during a compiled transition")
	}
}

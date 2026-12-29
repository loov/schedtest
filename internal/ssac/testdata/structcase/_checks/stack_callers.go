package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	step := func(label string) {
		t.Helper()
		if got, n := m.Offer(s, 0); got != label || n != 1 {
			t.Fatal("wrong pause", label, got, n, s)
		}
		s = m.Resume(s, st.Choice{Label: label})
	}
	step("caller")
	leaf, add, firstPC := -1, -1, s.Actors[0].Caller.PC
	for site, depth := range []int{firstSSA, secondSSA} {
		pc := s.Actors[0].Caller.PC
		if site == 1 && pc == firstPC {
			t.Fatal("same return destination", s)
		}
		for d := depth; d >= 0; d-- {
			f := s.Actors[0]
			if f.Caller.PC != pc || f.Caller.Depth != d {
				t.Fatal("lost caller", site, d, f)
			}
			label, shared := "add", &add
			if d == depth {
				label, shared = "leaf", &leaf
			}
			if *shared < 0 {
				*shared = f.PC
			}
			if f.PC != *shared {
				t.Fatal("expected one recursive body", site, label, f)
			}
			if d == 0 {
				// The zero-depth call writes from leaf. All other
				// calls reach their stores from the last add.
				a := m.Access(s, 0)
				if a.Unknown || a.Write&(1<<site) == 0 {
					t.Fatal("missing return store", site, label, a)
				}
			}
			step(label)
		}
		if s.W0 != 100+firstSSA*(firstSSA+1)/2 || site == 0 && s.W1 != 0 {
			t.Fatal("wrong first destination", site, s)
		}
	}
	if s.W1 != 10*(s.W0-100)+secondSSA*(secondSSA+1)/2 || s.Actors[0].Caller != (callerSSA{}) {
		t.Fatal("wrong second destination or retained caller", s)
	}
	step("done")
}

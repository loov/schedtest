package loops

import st "github.com/loov/schedtest"

// Choice resumes cost one instruction each. The loop spends four per
// trip and two on the final comparison and branch.
func limitEdge(s *st.Scenario) {
	s.Go("count", func(a *st.Actor) {
		n := a.Choose("extra", 3)
		for i := 0; i < 262142; i++ {
		}
		if n > 0 {
			if n > 1 {
				a.Step("last")
			}
		}
	})
}

func reset(s *st.Scenario) {
	s.Go("reset", func(a *st.Actor) {
		n := a.Choose("n", 2)
		for range 2 {
			for i := 0; i < 150000+n; i++ {
			}
			a.Step("again")
		}
	})
}

func spin(s *st.Scenario) {
	s.Go("spin", func(a *st.Actor) {
		if a.Choose("enter", 2) != 0 {
			for {
			}
		}
	})
}

// A read and a write park separately under SharedMemory. The ordinary
// loop has one resume after the choice, even though its bound varies.
func capturedBound(s *st.Scenario) {
	var n int
	s.Go("count", func(a *st.Actor) {
		limit := a.Choose("bound", 3)
		for n < limit {
			n++
		}
	})
	s.Invariant(func() bool { return n <= 2 })
}

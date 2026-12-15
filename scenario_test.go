package schedtest

import "testing"

func TestScenario(t *testing.T) {
	n := 0
	stats := Test(t, func(s *Scenario) {
		count := 0
		s.Group("add", 2, func(a *Actor) { a.Step("increment"); count++ })
		s.Invariant(func() bool { n++; return count <= 2 })
	})
	if !stats.Complete || stats.Runs != 2 || n != 4 {
		t.Fatal(stats, n)
	}
}

func TestExhaustive(t *testing.T) {
	p := Plan[int]{Machine: Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s < 2 {
				return "same", 2
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return s + 1 },
	}}
	if stats := Test(t, p); stats.Runs != 3 {
		t.Fatal(stats)
	}
	if stats := Test(t, p, Exhaustive); stats.Runs != 4 {
		t.Fatal(stats)
	}
}

func TestTimerCancellation(t *testing.T) {
	Test(t, func(s *Scenario) {
		s.AfterFunc("alarm", 0, func(a *Actor) { a.Step("later"); panic("ran cancelled operation") })
	}, WithOptions(Options{Schedule: "0"}))
}

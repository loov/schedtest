package maps

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

// Both the iterator and the map are live across Step. Canonicalizing
// the group compares the saved fields of both.
func groupRange(s *schedtest.Scenario) {
	s.Group("scan", 2, func(a *schedtest.Actor) {
		m := map[int]int{1: 5, 2: 7}
		sum := 0
		for k, v := range m {
			sum += v
			if k == 1 {
				a.Step("next")
			}
		}
		if sum != 12 {
			panic("lost map entry")
		}
	})
}

func TestGroupRange(t *testing.T) {
	fixturetest.Graph(t, groupRange, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	schedtest.Check(t, groupRange, schedtest.Options{Verify: true, Symmetry: true})
}

package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func counterFrom(start, multiplier int) func(int) int {
	return func(delta int) int {
		start += delta * multiplier
		return start
	}
}

func TestClosureRelocation(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		schedtest.ModelConfig{Mode: mode}.Check(t, func(s *schedtest.Scenario) {
			s.Go("count", func(a *schedtest.Actor) {
				// Drop the first counter so collection moves the second one's captures.
				counterFrom(0, 1)(1)
				count := counterFrom(7, 3)
				a.Step("move")
				if count(2) != 13 {
					panic("lost relocated captures")
				}
				a.Step("keep")
				if count(1) != 16 {
					panic("lost unchanged captures")
				}
			})
		}, schedtest.Options{})
	}
}

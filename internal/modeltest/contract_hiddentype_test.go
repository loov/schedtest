package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

type hiddenLevel struct{ n int }

type hiddenTank struct{ level hiddenLevel }

// fill has a type parameter with the name of the type that old saves.
//
//schedtest:ensures old(h.level).n+by == h.level.n
func fill[hiddenLevel any](h *hiddenTank, by, actual int, _ hiddenLevel) {
	h.level.n += actual
	by, h = 0, nil
	_, _ = by, h
}

// TestOldHiddenType runs an ensures whose saved value has a type that the
// function cannot name.
func TestOldHiddenType(t *testing.T) {
	checkRun(t, func(s *schedtest.Scenario) {
		var h hiddenTank
		s.Go("a", func(*schedtest.Actor) { fill(&h, 2, 2, "") })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		var h hiddenTank
		s.Go("a", func(*schedtest.Actor) { fill(&h, 2, 1, "") })
	}, "fill ensures old(h.level).n+by == h.level.n")
}

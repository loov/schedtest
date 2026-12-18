package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// TestInvariantDependencies checks that order reductions keep both orders of
// steps that write different words read by one invariant. The violation
// exists only in the intermediate state where both flags are set, so a
// reduction that ignored the invariant's reads would commute the steps and
// miss it.
func TestInvariantDependencies(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var x, y int
		s.Invariant(func() bool { return x+y < 2 })
		s.Go("x", func(a *schedtest.Actor) { a.Step("x"); x = 1; a.Step("x"); x = 0 })
		s.Go("y", func(a *schedtest.Actor) { a.Step("y"); y = 1; a.Step("y"); y = 0 })
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDPOR, schedtest.ReductionDynamicOrder} {
		_, err = m.Explore(schedtest.Options{Reduction: r})
		if err == nil || !strings.Contains(err.Error(), "invariant failed") {
			t.Fatal(r, err)
		}
	}
}

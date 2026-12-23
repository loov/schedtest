package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCompareHistory(t *testing.T) {
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{Mode: schedtest.ModelCompare}, 1,
		func(s int, in int) (int, int) { return in, in },
		func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Go("actor", func(a *schedtest.Actor) {
				for _, n := range []int{1, 2} {
					h.End(h.Begin(n), n)
				}
			})
		})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

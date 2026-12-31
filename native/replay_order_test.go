package native

import (
	"testing"

	"github.com/loov/schedtest/internal/search"
)

func TestTraceAtMergedLimit(t *testing.T) {
	m := search.Machine[int]{Actors: 1, Offer: func(int, int) (string, int) { return "loop", 1 }, Resume: func(s int, _ Choice) int { return s }}
	for _, native := range []bool{false, true} {
		run := m.Explore
		if native {
			run = func(o Options) (Stats, error) {
				return Explore(t, func(s *Scenario) {
					s.State = func(*State) {}
					s.Go("loop", func(a *Actor) {
						for {
							a.Step("loop")
						}
					})
				}, o)
			}
		}
		for _, limit := range []int{2, 3} {
			for _, schedule := range []string{"", "0,0"} {
				_, err := run(Options{MaxSteps: limit, Schedule: schedule, Trace: func([]Choice) { panic("trace") }})
				if limit == 2 && !search.Has[PathLimit](err) || limit == 3 && !search.Has[*PanicFailure](err) {
					t.Errorf("native %v, limit %d, schedule %q: %v", native, limit, schedule, err)
				}
			}
		}
	}
}

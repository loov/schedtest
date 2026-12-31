package native

import (
	"fmt"
	"testing"
)

// Replay records the outcome of running one explicit native path.
type Replay struct {
	Schedule string // encoded path
	Failure  error  // scenario failure, if any
	Terminal bool   // the optional final check failed
}

// ReplayRoute follows route once, without retrying failures. It returns
// an error if the actual choices differ from the requested path. The
// optional finish callback runs after all actors have returned and
// the scenario's Terminal check has passed.
func ReplayRoute(t *testing.T, setup func(*Scenario), route []Choice, finish func() error) (Replay, error) {
	var result Replay
	if len(route) == 0 {
		return result, fmt.Errorf("schedtest: expected a nonempty native path")
	}
	result.Schedule = Schedule(route)
	var actual []Choice
	// Call search directly. Explore would minimize the failure and
	// repeat the scenario's external calls on every retry. Actors may
	// have more steps after the route, so leave room in the limit.

	scenario := func(r *Scheduler) {
		r.scenario, r.orderedStop = true, true
		setup(&Scenario{r})
		if finish != nil {
			// As in linearTerminal, check the history only after all
			// actors finish and before reporting unmet progress. A
			// schedule may stop while an actor still offers a step.
			terminal := r.Terminal
			r.Terminal = func() error {
				if terminal != nil {
					if err := terminal(); err != nil {
						return err
					}
				}
				for i, a := range r.actors {
					if !a.finished() {
						if terminal != nil || r.Blocked != nil {
							return nil // leave the blocked path to the scenario
						}
						return Deadlock(i)
					}
				}
				result.Terminal = true
				err := finish()
				result.Terminal = err != nil
				return err
			}
		}
	}
	_, result.Failure = searchPaths(t, scenario, Options{Schedule: result.Schedule, MaxSteps: len(route) + 1, Trace: func(path []Choice) { actual = path }})
	if len(actual) != len(route) {
		return result, fmt.Errorf("schedtest: native replay stopped after %d of %d steps", len(actual), len(route))
	}
	for i, c := range actual {
		if c.Actor != route[i].Actor || c.Variant != route[i].Variant || c.Label != route[i].Label {
			return result, fmt.Errorf("schedtest: native step %d changed from %s to %s", i+1, route[i], c)
		}
	}
	return result, nil
}

package search

import (
	"fmt"
	"testing"
)

// NativeReplay describes one replay with the real Go implementation.
// Reproduced means the native failure matches the modeled one. A mismatch
// can also mean Go ran operations in a different order between steps.
type NativeReplay struct {
	Reference    error
	Schedule     string
	Replacements []string
	Native       error
	Reproduced   bool
}

// ReplayNative checks failure on the original compiled machine, then
// runs the real Go scenario in the recorded order of actor entries,
// Step and Choose calls. Keep the initial state and callbacks unchanged.
// Use only when external calls are safe to repeat and the actors can
// stop at explicit steps.
func (m Machine[Snapshot]) ReplayNative(t *testing.T, failure error) (NativeReplay, error) {
	t.Helper()
	f, ok := SearchFailure(failure)
	if !ok || m.bind.Native == nil {
		return NativeReplay{}, fmt.Errorf("schedtest: expected a failure from a compiled model")
	}
	if !m.unmodifiedCompiledMachine() {
		return NativeReplay{}, fmt.Errorf("schedtest: native projection requires an unmodified compiled machine")
	}
	if err := CheckPanicNil(); err != nil {
		return NativeReplay{}, err
	}
	return m.bind.Native(t, f)
}

// replayFunc reruns a model failure against the original Go code.
type ReplayFunc func(*testing.T, *Failure) (NativeReplay, error)

// runRoute executes one validated projection. Check the actual choices
// before comparing failures, including the native names of group members.
func (result *NativeReplay) RunRoute(t *testing.T, route []Choice, setup func(*Scenario), finish func() error) (bool, error) {
	result.Schedule = Schedule(route)
	var actual []Choice
	// Call search directly. Explore would minimize the failure and
	// repeat the scenario's external calls on every retry. Actors may
	// have more steps after the route, so leave room in the limit.
	var nativeTerminal bool
	scenario := func(r *Scheduler) {
		r.Scenario, r.orderedStop = true, true
		setup(&Scenario{r})
		if finish != nil {
			// As in linearTerminal, check the history only after all
			// actors finish and before reporting unmet progress. A
			// schedule may stop while an actor still offers a step.
			r.final = func() error {
				for i, a := range r.actors {
					if !a.finished() {
						return Deadlock(i)
					}
				}
				nativeTerminal = true
				err := finish()
				nativeTerminal = err != nil
				return err
			}
		}
	}
	_, result.Native = SearchPaths(t, scenario, Options{Schedule: result.Schedule, MaxSteps: len(route) + 1, Trace: func(path []Choice) { actual = path }})
	if len(actual) != len(route) {
		return nativeTerminal, fmt.Errorf("schedtest: native replay stopped after %d of %d steps", len(actual), len(route))
	}
	for i, c := range actual {
		if c.Actor != route[i].Actor || c.Variant != route[i].Variant || c.Label != route[i].Label {
			return nativeTerminal, fmt.Errorf("schedtest: native step %d changed from %s to %s", i+1, route[i], c)
		}
	}
	return nativeTerminal, nil
}

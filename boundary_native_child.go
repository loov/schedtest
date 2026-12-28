//go:build schedtest_ssa

package schedtest

import (
	"fmt"
	"slices"
	"testing"
)

type SSANativeProjection = nativeProjection

// Recompute the route against the original machine before starting
// any Go actor. Use the actual path, since a requested replay can have
// extra choices beyond the first violation.
func compiledNative(m Machine[ModelState], setup func(*Scenario), plan nativeProjection) replayFunc {
	return func(t *testing.T, f *Failure) (NativeReplay, error) {
		var result NativeReplay
		if plan.Reject != "" {
			return result, fmt.Errorf("schedtest: %s", plan.Reject)
		}
		for _, c := range f.Reproducer() {
			if c.Actor < 0 || c.Variant < 0 || c.Delay != 0 {
				return result, fmt.Errorf("schedtest: invalid choice in native projection")
			}
		}
		r := m.newReplay(Options{Stutter: f.stutter, MaxSteps: f.requestLimit})
		result.Reference = r.run(f.Reproducer())
		if progressFailure(f.reportCause()) && r.due && r.open {
			return result, fmt.Errorf("schedtest: native projection cannot verify that actors stutter forever")
		}
		want, ok := f.reportCause().(Violation)
		if !ok {
			return result, fmt.Errorf("schedtest: compiled native projection requires a violation")
		}
		if result.Reference != want || len(r.path) == 0 || !slices.Equal(r.path, f.ran()) {
			return result, fmt.Errorf("schedtest: compiled replay disagrees with failure: %v", result.Reference)
		}
		if _, err := result.runRoute(t, r.path, setup, nil); err != nil {
			return result, err
		}
		if plan.Assertion != "" {
			result.Reproduced = plan.matchesAssertion(want, result.Native)
			return result, nil
		}
		var err error
		result.Reproduced, err = sameOutcome(want, result.Native)
		return result, err
	}
}

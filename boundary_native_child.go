//go:build schedtest_ssa

package schedtest

import (
	"fmt"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
)

type NativeProjection = projection[any]

// Recompute the route against the original machine before starting
// any Go actor. Use the actual path, since a requested replay can have
// extra choices beyond the first violation.
func (b *frameBinding) compiledNative(m modelMachine, setup func(*Scenario)) search.ReplayFunc {
	return func(t *testing.T, f *Failure) (NativeReplay, error) {
		var result NativeReplay
		plan := b.plan
		// A full-copy replay can identify the actual panic payload
		// even when a runtime fault has no explicit panic site, or
		// when a static check sees several possible panic sites.
		// It also checks implicit operations and deferred cleanup
		// before starting an actor. A recovered panic may precede
		// an assertion, so the final cause alone can't tell us this.
		want := search.ReportCause(f)
		_, panicked := want.(search.ModelPanic) //nolint:errorlint // Compare the exact result of the compiled step.
		constantPanic := plan.Panic != nil || plan.NilPanic
		managed := !b.cfg.SharedMemory && (b.variant != "" || b.features&(implicitSteps|actorDefers) != 0 || panicked && (!constantPanic || plan.Reject != ""))
		if !managed && plan.Reject != "" {
			return result, fmt.Errorf("schedtest: %s", plan.Reject)
		}
		route := f.Reproducer()
		for _, c := range route {
			if c.Actor < 0 || c.Variant < 0 || c.Delay != 0 {
				return result, fmt.Errorf("schedtest: invalid choice in native projection")
			}
		}
		r := search.NewReplay(m, search.ReplayLimits(f))
		result.Reference = r.Run(route)
		if len(r.Path) == 0 || !slices.Equal(r.Path, search.Ran(f)) {
			return result, fmt.Errorf("schedtest: compiled route disagrees with failure")
		}
		if managed {
			same, err := sameOutcome(want, result.Reference)
			if err != nil {
				return result, err
			}
			if !same {
				return result, fmt.Errorf("schedtest: compiled replay disagrees with failure: %v", result.Reference)
			}
			ref, err := b.managed(nil)
			if err != nil {
				return result, err
			}
			return search.Bind(&ref).Native(t, f)
		}
		switch cause := want.(type) { //nolint:errorlint // Compare the exact result of the compiled step.
		case Violation, search.ModelPanic:
			// A nonconstant panic already selected managed replay.
		case ProgressError:
			// A terminal failure and stuttering have the same error.
			// Only the former has a finite witness in native Go.
			if cause.CycleStart >= 0 {
				return result, fmt.Errorf("schedtest: native projection cannot verify progress cycles")
			}
			if r.Due && r.Open {
				return result, fmt.Errorf("schedtest: native projection cannot verify that actors stutter forever")
			}
		default:
			return result, fmt.Errorf("schedtest: compiled native projection requires a violation, constant panic or terminal progress failure")
		}
		if result.Reference != want { //nolint:errorlint // Compare the exact result of the compiled step.
			return result, fmt.Errorf("schedtest: compiled replay disagrees with failure: %v", result.Reference)
		}
		replay, err := native.ReplayRoute(t, setup, r.Path, nil)
		result.Schedule, result.Native = replay.Schedule, replay.Failure
		if err != nil {
			return result, err
		}
		if panicked {
			result.Reproduced = matchesNativePanic(plan, result.Native)
			return result, nil
		}
		if violation, ok := want.(Violation); ok && plan.Assertion != "" { //nolint:errorlint // Compare the exact result of the compiled step.
			result.Reproduced = plan.matchesAssertion(violation, result.Native)
			return result, nil
		}
		result.Reproduced, err = sameOutcome(want, result.Native)
		return result, err
	}
}

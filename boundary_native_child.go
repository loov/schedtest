//go:build schedtest_ssa

package schedtest

import (
	"fmt"
	"slices"
	"testing"
)

type NativeProjection = projection[any]

// Recompute the route against the original machine before starting
// any Go actor. Use the actual path, since a requested replay can have
// extra choices beyond the first violation.
func (b *frameBinding) compiledNative(m Machine[ModelState], setup func(*Scenario)) replayFunc {
	return func(t *testing.T, f *Failure) (NativeReplay, error) {
		var result NativeReplay
		plan := b.plan
		// A full-copy replay can identify the actual panic payload
		// even when a runtime fault has no explicit panic site, or
		// when a static check sees several possible panic sites.
		// It also checks implicit operations and deferred cleanup
		// before starting an actor. A recovered panic may precede
		// an assertion, so the final cause alone can't tell us this.
		_, panicked := f.reportCause().(modelPanic) //nolint:errorlint // Compare the exact result of the compiled step.
		constantPanic := plan.Panic != nil || plan.NilPanic
		project := !b.cfg.SharedMemory && (b.variant != "" || b.features&(implicitSteps|actorDefers) != 0 || panicked && (!constantPanic || plan.Reject != ""))
		if !project && plan.Reject != "" {
			return result, fmt.Errorf("schedtest: %s", plan.Reject)
		}
		for _, c := range f.Reproducer() {
			if c.Actor < 0 || c.Variant < 0 || c.Delay != 0 {
				return result, fmt.Errorf("schedtest: invalid choice in native projection")
			}
		}
		r := m.newReplay(Options{Stutter: f.stutter, MaxSteps: f.requestLimit})
		result.Reference = r.run(f.Reproducer())
		want := f.reportCause()
		if project {
			if len(r.path) == 0 || !slices.Equal(r.path, f.ran()) {
				return result, fmt.Errorf("schedtest: compiled route disagrees with failure")
			}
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
			return ref.native(t, f)
		}
		switch cause := want.(type) { //nolint:errorlint // Compare the exact result of the compiled step.
		case Violation:
		case modelPanic:
			if !constantPanic {
				return result, fmt.Errorf("schedtest: native projection needs a verified constant panic")
			}
		case ProgressError:
			// A terminal failure and stuttering have the same error.
			// Only the former has a finite witness in native Go.
			if cause.CycleStart >= 0 {
				return result, fmt.Errorf("schedtest: native projection cannot verify progress cycles")
			}
			if r.due && r.open {
				return result, fmt.Errorf("schedtest: native projection cannot verify that actors stutter forever")
			}
		default:
			return result, fmt.Errorf("schedtest: compiled native projection requires a violation, constant panic or terminal progress failure")
		}
		if result.Reference != want || len(r.path) == 0 || !slices.Equal(r.path, f.ran()) { //nolint:errorlint // Compare the exact result of the compiled step.
			return result, fmt.Errorf("schedtest: compiled replay disagrees with failure: %v", result.Reference)
		}
		if _, err := result.runRoute(t, r.path, setup, nil); err != nil {
			return result, err
		}
		if _, ok := want.(modelPanic); ok { //nolint:errorlint // Compare the exact result of the compiled step.
			result.Reproduced = matchesNativePanic(plan, result.Native)
			return result, nil
		}
		if violation, ok := want.(Violation); ok && plan.Assertion != "" { //nolint:errorlint // Compare the exact result of the compiled step.
			result.Reproduced = plan.matchesAssertion(violation, result.Native)
			return result, nil
		}
		var err error
		result.Reproduced, err = sameOutcome(want, result.Native)
		return result, err
	}
}

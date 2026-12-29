//go:build schedtest_ssa

package schedtest

import (
	"fmt"
	"slices"
	"testing"
)

type SSANativeProjection = projection[any]

// Recompute the route against the original machine before starting
// any Go actor. Use the actual path, since a requested replay can have
// extra choices beyond the first violation.
func compiledNative(m Machine[ModelState], setup func(*Scenario), plan SSANativeProjection, b frameBinding) replayFunc {
	return func(t *testing.T, f *Failure) (NativeReplay, error) {
		var result NativeReplay
		// A full-copy replay can identify the actual panic payload
		// even when a static check sees several possible panic sites.
		// It also checks implicit operations before starting an actor.
		_, panicked := f.reportCause().(modelPanic)
		project := !b.cfg.SharedMemory && (b.variant || b.features&implicitSteps != 0 || panicked && plan.Reject != "")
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
			ref, err := b.managedMachine()
			if err != nil {
				return result, err
			}
			return ref.native(t, f)
		}
		switch cause := want.(type) {
		case Violation:
		case modelPanic:
			if plan.Panic == nil && !plan.NilPanic {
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
		if result.Reference != want || len(r.path) == 0 || !slices.Equal(r.path, f.ran()) {
			return result, fmt.Errorf("schedtest: compiled replay disagrees with failure: %v", result.Reference)
		}
		if _, err := result.runRoute(t, r.path, setup, nil); err != nil {
			return result, err
		}
		if _, ok := want.(modelPanic); ok {
			result.Reproduced = matchesNativePanic(plan, result.Native)
			return result, nil
		}
		if violation, ok := want.(Violation); ok && plan.Assertion != "" {
			result.Reproduced = plan.matchesAssertion(violation, result.Native)
			return result, nil
		}
		var err error
		result.Reproduced, err = sameOutcome(want, result.Native)
		return result, err
	}
}

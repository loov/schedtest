package schedtest

import (
	"fmt"
	"slices"
	"strings"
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

// ReplayNative projects a failing copied schedule onto actor entry,
// Step and Choose. The scenario runs again, including real external calls.
// Use only with scenarios that can stop between explicit steps.
func (m Machine[Snapshot]) ReplayNative(t *testing.T, failure error) (NativeReplay, error) {
	t.Helper()
	f, ok := find[*Failure](failure)
	if !ok || m.native == nil {
		return NativeReplay{}, fmt.Errorf("schedtest: expected a failure from the interpreted runner")
	}
	return m.native(t, f)
}

// replayFunc reruns a model failure against the original Go code.
type replayFunc func(*testing.T, *Failure) (NativeReplay, error)

// nativeRunner projects a full-copy replay onto native entry and explicit
// choice points, then compares the results.
func nativeRunner(p *program, cfg ModelConfig, setup func(*Scenario), finish func() error) replayFunc {
	return func(t *testing.T, f *Failure) (NativeReplay, error) {
		var result NativeReplay
		for key := range cfg.Replace {
			result.Replacements = append(result.Replacements, key)
		}
		result.Replacements = append(result.Replacements, cfg.Yield...)
		result.Replacements = append(result.Replacements, cfg.Reject...)
		slices.Sort(result.Replacements)
		if len(cfg.Overlay) > 0 {
			return result, fmt.Errorf("schedtest: native replay cannot apply source overlays")
		}
		if cfg.SharedMemory {
			return result, fmt.Errorf("schedtest: native projection does not control memory accesses")
		}
		if p.waiters {
			return result, fmt.Errorf("schedtest: native projection cannot observe condition waiters")
		}
		if p.probes {
			return result, fmt.Errorf("schedtest: native projection cannot isolate Can probes")
		}
		progress, checkingProgress := find[ProgressError](f.Cause)
		if checkingProgress && progress.CycleStart >= 0 {
			return result, fmt.Errorf("schedtest: native projection cannot verify progress cycles")
		}
		if p.children != 0 {
			return result, fmt.Errorf("schedtest: native projection does not control dynamic goroutines")
		}
		if p.timed || has[Deadlock](f.Cause) {
			return result, fmt.Errorf("schedtest: native projection does not support timers or deadlocks")
		}
		// Use the full-copy runner for projection. A mismatch here
		// precedes any differences introduced by the native runtime.
		ref := p.fullCopy()
		var route []Choice
		// The checks panic if the reference step of a linear case does.
		err := func() error {
			defer catchPanic(&result.Reference)
			state := ref.Initial
			pending := checkingProgress && ref.Eventually != nil && !ref.Eventually(state)
			for i, c := range f.Reproducer() {
				if c.Actor < 0 || c.Actor >= ref.Actors {
					return fmt.Errorf("schedtest: %w", unavailable(i, c))
				}
				label, n := ref.Offer(state, c.Actor)
				if c.Variant < 0 || c.Variant >= n {
					return fmt.Errorf("schedtest: %w", unavailable(i, c))
				}
				c.Label = label
				if native, visible := ref.model.nativeStep(state, c.Actor); visible {
					c.Label = native
					route = append(route, c)
				}
				next := ref.Resume(state, c)
				if result.Reference = ref.checkStep(state, c, next); result.Reference != nil {
					break
				}
				state = next
				pending = pending && !ref.Eventually(state)
			}
			if result.Reference == nil {
				var offers []alternative
				offers, result.Reference = ref.expand(nil, &state)
				if result.Reference == nil && pending {
					if len(offers) > 0 {
						return fmt.Errorf("schedtest: native projection cannot verify that actors stutter forever")
					}
					result.Reference = ProgressError{-1}
				}
			}
			return nil
		}()
		if err != nil {
			return result, err
		}
		if !sameOutcome(f.Cause, result.Reference) {
			return result, fmt.Errorf("schedtest: full-copy replay disagrees with model: %v", result.Reference)
		}
		if len(route) == 0 {
			return result, fmt.Errorf("schedtest: no visible native step")
		}
		result.Schedule = Schedule(route)
		var actual []Choice
		// Call search directly. Explore would minimize the failure and
		// repeat the scenario's external calls on every retry. Actors may
		// have more steps after the route, so leave room in the limit.
		scenario := func(r *Run) { r.scenario = true; setup(&Scenario{r}) }
		_, result.Native = search(t, scenario, Options{Schedule: result.Schedule, MaxSteps: len(route) + 1, Trace: func(path []Choice) { actual = path }})
		if len(actual) != len(route) {
			return result, fmt.Errorf("schedtest: native replay stopped after %d of %d steps", len(actual), len(route))
		}
		for i, c := range actual {
			if c.Actor != route[i].Actor || c.Variant != route[i].Variant || c.Label != route[i].Label {
				return result, fmt.Errorf("schedtest: native step %d changed from %s to %s", i+1, route[i], c)
			}
		}
		if result.Native == nil && finish != nil {
			func() {
				defer catchPanic(&result.Native)
				result.Native = finish()
			}()
		}
		result.Reproduced = sameOutcome(f.Cause, result.Native)
		return result, nil
	}
}

// sameOutcome compares model and native failures after removing
// runner-specific wrappers.
func sameOutcome(want, got error) bool {
	if got == nil {
		return false
	}
	if failure, ok := find[*Failure](got); ok {
		got = failure.Cause
	}
	if samePanic(want, got) {
		return true
	}
	if p, ok := find[*panicFailure](got); ok {
		message := strings.TrimPrefix(p.message, "panic: ")
		if reason, ok := violationReason(message); ok {
			v, ok := find[Violation](want)
			return ok && (string(v) == reason || strings.HasSuffix(string(v), ": "+reason))
		}
		fault, ok := find[Fault](want)
		return ok && strings.HasSuffix(string(fault), ": "+p.message)
	}
	return failureSignature(want) == failureSignature(got)
}

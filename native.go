package schedtest

import (
	"fmt"
	"go/types"
	"maps"
	"reflect"
	"runtime"
	"slices"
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

func (cfg ModelConfig) replacementNames() []string {
	names := slices.Collect(maps.Keys(cfg.Replace))
	names = append(names, cfg.Yield...)
	names = append(names, cfg.Reject...)
	slices.Sort(names)
	return names
}

// nativeRunner projects a full-copy replay onto native entry and explicit
// choice points, then compares the results.
func nativeRunner(p *program, replacements []string, setup func(*Scenario), finish func() error) replayFunc {
	return func(t *testing.T, f *Failure) (NativeReplay, error) {
		result := NativeReplay{Replacements: slices.Clone(replacements)}
		if len(p.overlay) > 0 {
			return result, fmt.Errorf("schedtest: native replay cannot apply source overlays")
		}
		if p.sharedMemory {
			return result, fmt.Errorf("schedtest: native projection does not control memory accesses")
		}
		if p.waiters {
			return result, fmt.Errorf("schedtest: native projection cannot observe condition waiters")
		}
		if len(p.goals) != 0 || len(p.responses) != 0 {
			return result, fmt.Errorf("schedtest: native projection does not support Cover or LeadsTo")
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
		var payload any
		ref.model.projectedPanic = &payload
		var route []Choice
		resume := ref.Resume
		ref.Resume = func(state ModelState, c Choice) ModelState {
			if label, visible := ref.model.nativeStep(state, c.Actor); visible {
				route = append(route, Choice{Actor: c.Actor, Variant: c.Variant, Label: label})
			}
			return resume(state, c)
		}
		r := ref.newReplay(Options{Stutter: f.stutter})
		result.Reference = r.run(f.Reproducer())
		if checkingProgress && r.due && r.open {
			return result, fmt.Errorf("schedtest: native projection cannot verify that actors stutter forever")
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
		if p, ok := find[*panicFailure](result.Native); ok && payload != nil {
			if named, ok := payload.(namedPanic); ok {
				// Native errors also carry their original value. The
				// normalized payload keeps only the error text.
				value := p.payload
				if p.value != nil {
					value = p.value
				}
				result.Reproduced = named.matches(value)
			} else {
				result.Reproduced = payload == p.payload
			}
		} else {
			result.Reproduced = sameOutcome(f.Cause, result.Native)
		}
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
		if reason, ok := p.value.(Violation); ok { //nolint:errorlint // Only a direct assertion panic counts.
			v, ok := find[Violation](want)
			return ok && v == reason
		}
		return false
	}
	return failureSignature(want) == failureSignature(got)
}

// An error panic and a string panic can print alike.
type errorPayload string

func nativePayload(value any, text string) any {
	switch value.(type) {
	case Violation:
		return value
	case runtime.Error:
		return runtimeError(text)
	case error:
		return errorPayload(text)
	}
	return value
}

// namedPanic bridges the interpreter's go/types declaration and the
// native type descriptor without losing the underlying scalar.
type namedPanic struct {
	typ   *types.Named
	value any
}

func (p namedPanic) matches(x any) bool {
	t := reflect.TypeOf(x)
	base := reflect.TypeOf(p.value)
	return t != nil && t.Kind() == base.Kind() && t.PkgPath() == p.typ.Obj().Pkg().Path() && t.Name() == runtimeIdentifier(p.typ) &&
		reflect.ValueOf(x).Convert(base).Interface() == p.value
}

func (v *Executor) panicPayload(t types.Type, x int64) any {
	value := v.formatArg(t, x)
	if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj().Pkg() != nil {
		if _, basic := n.Underlying().(*types.Basic); basic {
			return namedPanic{n, value}
		}
	}
	return value
}

// projectPanic records the value that escaped a deferred call or interface.
func (v *Executor) projectPanic(x int64) {
	if v.projectedPanic == nil {
		return
	}
	if kindOf(x) != wordBox && v.builtinError(x) {
		*v.projectedPanic = errorPayload(v.errorText(x))
		return
	}
	if kindOf(x) != wordBox {
		return
	}
	box := v.values[-stackBase-x]
	if box[0] == v.runtimeError {
		*v.projectedPanic = runtimeError(v.text[box[1]])
	} else {
		*v.projectedPanic = v.panicPayload(v.dynamicType(x), box[1])
	}
}

package schedtest

import (
	"fmt"
	"go/types"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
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

// readOnlyGlobal checks that replay can use the process global in place
// of the model's fresh copy. A fixed map or channel can still be mutated
// through a load, including one in a generic instantiation.
func (p *program) readOnlyGlobal(init initializer) bool {
	if init.mutable || init.receiver {
		return false
	}
	if init.channel == nil && init.table == nil {
		return init.value != nil || p.globalFuncs[init.global] != nil
	}
	seen := map[ssa.Value]bool{}
	for _, fn := range p.functions {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				if load, ok := ins.(*ssa.UnOp); ok && load.X == init.global && !readsContent(load, seen) {
					return false
				}
			}
		}
	}
	return true
}

// nativeRunner projects a full-copy replay onto native entry and explicit
// choice points, then compares the results.
func nativeRunner(p *program, replacements []string, setup func(*Scenario), finish func() error) replayFunc {
	return func(t *testing.T, f *Failure) (NativeReplay, error) {
		result := NativeReplay{Replacements: slices.Clone(replacements)}
		if len(p.overlay) > 0 {
			return result, fmt.Errorf("schedtest: native replay cannot apply source overlays")
		}
		// Even a call the model skipped can run in Go. The closure would
		// report to the captured test instead of the native actor.
		if p.capturesTest {
			return result, fmt.Errorf("schedtest: native projection cannot isolate a captured *testing.T, use Actor.Fatal or Actor.Fatalf")
		}
		for _, init := range p.globals {
			if !p.readOnlyGlobal(init) {
				return result, fmt.Errorf("schedtest: native projection cannot isolate mutable global %s at %s", init.global, init.global.Pkg.Prog.Fset.Position(init.global.Pos()))
			}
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
		// Replay stops at a failed check before advancing its state.
		last := ref.Initial
		resume := ref.Resume
		ref.Resume = func(state ModelState, c Choice) ModelState {
			if label, visible := ref.model.nativeStep(state, c.Actor); visible {
				route = append(route, Choice{Actor: c.Actor, Variant: c.Variant, Label: label})
			}
			last = resume(state, c)
			return last
		}
		r := ref.newReplay(Options{Stutter: f.stutter})
		result.Reference = r.run(f.Reproducer())
		if checkingProgress && r.due && r.open {
			return result, fmt.Errorf("schedtest: native projection cannot verify that actors stutter forever")
		}
		if !sameOutcome(f.Cause, result.Reference) {
			return result, fmt.Errorf("schedtest: full-copy replay disagrees with model: %v", result.Reference)
		}
		if reason, ok := payload.(fatalUnlock); ok {
			return result, fmt.Errorf("schedtest: native projection would cause a fatal error: %s", reason)
		}
		if typed, ok := payload.(typedPanic); ok && !projectable(typed.typ, false) {
			return result, fmt.Errorf("schedtest: native projection cannot compare panic payload of type %s", typed.typ)
		}
		if len(route) == 0 {
			return result, fmt.Errorf("schedtest: no visible native step")
		}
		if err := ref.model.checkNativeDefers(last); err != nil {
			return result, err
		}
		result.Schedule = Schedule(route)
		var actual []Choice
		// Call search directly. Explore would minimize the failure and
		// repeat the scenario's external calls on every retry. Actors may
		// have more steps after the route, so leave room in the limit.
		scenario := func(r *Run) {
			r.scenario, r.orderedStop = true, true
			setup(&Scenario{r})
		}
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
			if typed, ok := payload.(typedPanic); ok {
				// Use the original value for typed errors. Distinct
				// values of one type can have the same Error text.
				value := p.payload
				if p.value != nil {
					value = p.value
				}
				if typed.program.sameType(typed.typ, reflect.TypeOf(value)) {
					want := reflect.New(reflect.TypeOf(value)).Elem()
					typed.program.unpackOperation(want, typed.word)
					result.Reproduced = want.Interface() == value
				}
			} else {
				result.Reproduced = payload == p.payload
			}
		} else {
			result.Reproduced = sameOutcome(f.Cause, result.Native)
		}
		return result, nil
	}
}

// checkNativeDefers runs the cleanup that native actors perform on
// panic or cancellation. The model can stop at an unrecoverable panic
// or leave a peer parked at Step, with a fatal unlock still pending.
func (p *program) checkNativeDefers(last ModelState) error {
	// An actor that failed inside its step unwinds before the scheduler
	// cancels peers parked at explicit gates. Run.stop releases those in
	// registration order during native replay.
	state := p.view(last)
	var order []int
	for id, actor := range state.actors {
		if !slices.ContainsFunc(actor.frames, func(f frame) bool { return len(f.defers) > 0 }) {
			continue
		}
		if actor.variants == 0 {
			order = slices.Insert(order, 0, id)
		} else {
			order = append(order, id)
		}
	}
	if len(order) == 0 {
		return nil
	}
	cleanup := state.copyAll()
	cleanup.failure = ""
	var payload any
	p.projectedPanic = &payload
	for _, id := range order {
		t := &cleanup.actors[id]
		t.top().unwind = exiting
		// Pass automatic gaps between cleanup operations. An explicit
		// wait or a loop that exhausts the step budget is unsafe.
		for range defaultMaxSteps {
			t.variants = 0
			v := Executor{image: cleanup, t: t}
			v.run()
			if t.variants != delivered || cleanup.failure != "" {
				break
			}
		}
		if reason, ok := payload.(fatalUnlock); ok {
			return fmt.Errorf("schedtest: native projection would cause a fatal error in actor %d cleanup: %s", id, reason)
		}
		if cleanup.failure != "" {
			return fmt.Errorf("schedtest: native projection cannot finish actor %d cleanup: %s", id, cleanup.failure)
		}
		if len(t.frames) > 0 {
			return fmt.Errorf("schedtest: native projection cannot finish actor %d cleanup at %s", id, t.site())
		}
	}
	return nil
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

// A fatalUnlock is a matchable model fault, but Go would terminate the
// process before a native actor could report it.
type fatalUnlock string

// A custom error and a built-in error can print alike, as can an
// errors.New value and a wrapper around it.
type errorPayload struct {
	typ  reflect.Type
	text string
}

func nativePayload(value any, text string) any {
	switch value.(type) {
	case Violation:
		return value
	case error:
		// Code under test can implement runtime.Error too.
		if _, ok := value.(runtime.Error); ok {
			t := reflect.TypeOf(value)
			if t.Kind() == reflect.Pointer {
				t = t.Elem()
			}
			if t.PkgPath() == "runtime" {
				return runtimeError(text)
			}
		}
		return errorPayload{reflect.TypeOf(value), text}
	}
	return value
}

// typedPanic keeps a packed value until replay provides the native type.
// The history decoder handles the same scalar, struct and array layouts.
type typedPanic struct {
	program *program
	typ     types.Type
	word    int64
}

// projectable accepts only values the history decoder can reconstruct.
// A type argument only contributes its name. Following a named argument's
// underlying type would loop for T struct{ Field Tag[T] }.
func projectable(t types.Type, nameOnly bool) bool {
	if n, ok := types.Unalias(t).(*types.Named); ok {
		// Reflection omits the enclosing function of local declarations.
		obj := n.Origin().Obj()
		if pkg := obj.Pkg(); pkg != nil && obj.Parent() != pkg.Scope() {
			return false
		}
		for arg := range n.TypeArgs().Types() {
			if !projectable(arg, true) {
				return false
			}
		}
		if nameOnly {
			return true
		}
	}
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		return nameOnly && projectable(u.Elem(), true)
	case *types.Slice:
		return nameOnly && projectable(u.Elem(), true)
	case *types.Chan:
		return nameOnly && projectable(u.Elem(), true)
	case *types.Map:
		return nameOnly && projectable(u.Key(), true) && projectable(u.Elem(), true)
	case *types.Interface:
		return nameOnly && u.Empty()
	case *types.Basic:
		return nameOnly || u.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
	case *types.Struct:
		if _, ok := specialKind(t); ok {
			return false
		}
		for f := range u.Fields() {
			if !f.Exported() || !projectable(f.Type(), nameOnly) {
				return false
			}
		}
		return true
	case *types.Array:
		return projectable(u.Elem(), nameOnly)
	}
	return false
}

// sameType checks the declaration and the complete layout before decoding.
// For an unnamed struct its field names, tags and embedding matter too.
func (p *program) sameType(t types.Type, actual reflect.Type) bool {
	if actual == nil {
		return false
	}
	if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj().Pkg() != nil {
		if n.Obj().Pkg().Path() != actual.PkgPath() || runtimeIdentifier(n) != actual.Name() {
			return false
		}
	} else if actual.PkgPath() != "" {
		return false
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return reflect.TypeOf(p.formatArg(u, 0)).Kind() == actual.Kind()
	case *types.Array:
		return actual.Kind() == reflect.Array && int64(actual.Len()) == u.Len() && p.sameType(u.Elem(), actual.Elem())
	case *types.Struct:
		if _, ok := specialKind(t); ok {
			return actual.Kind() == reflect.Struct
		}
		if actual.Kind() != reflect.Struct || actual.NumField() != u.NumFields() {
			return false
		}
		for i := range u.NumFields() {
			f := u.Field(i)
			field := actual.Field(i)
			if f.Name() != field.Name || f.Embedded() != field.Anonymous || u.Tag(i) != string(field.Tag) || !p.sameType(f.Type(), field.Type) {
				return false
			}
		}
		return true
	}
	return false
}

func (v *Executor) panicPayload(t types.Type, x int64) any {
	return typedPanic{v.program, t, x}
}

// projectPanic records the value that escaped a deferred call or interface.
func (v *Executor) projectPanic(x int64) {
	if v.projectedPanic == nil {
		return
	}
	if kindOf(x) != wordBox && v.builtinError(x) {
		*v.projectedPanic = errorPayload{v.builtinErrorType(x), v.errorText(x)}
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

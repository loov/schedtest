package schedtest

import (
	"context"
	"errors"
	"fmt"
	"go/types"
	"maps"
	"os"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
	"golang.org/x/tools/go/ssa"
)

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
func (p *modelExecution) readOnlyGlobal(init initializer) bool {
	if init.mutable || init.receiver {
		return false
	}
	if init.channel == nil && init.table == nil {
		return init.value != nil || init.box != nil || p.globalFuncs[init.global] != nil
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
func nativeRunner(p *modelExecution, replacements []string, setup func(*Scenario), finish func() error) search.ReplayFunc {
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
		cause := search.ReportCause(f)
		progress, checkingProgress := search.Find[ProgressError](cause)
		if checkingProgress && progress.CycleStart >= 0 {
			return result, fmt.Errorf("schedtest: native projection cannot verify progress cycles")
		}
		if p.children != 0 {
			return result, fmt.Errorf("schedtest: native projection does not control dynamic goroutines")
		}
		if p.timed || search.Has[Deadlock](cause) {
			return result, fmt.Errorf("schedtest: native projection does not support timers or deadlocks")
		}
		// Use the full-copy runner for projection. A mismatch here
		// precedes any differences introduced by the native runtime.
		ref := p.fullCopy()
		exec := managed(ref)
		var payload any
		exec.projectedPanic = &payload
		var route []Choice
		var projectionErr error
		// Replay stops at a failed check before advancing its state.
		last := ref.Initial
		resume := ref.Resume
		ref.Resume = func(state ModelState, c Choice) ModelState {
			if label, visible := exec.nativeStep(state, c.Actor); visible {
				route = append(route, Choice{Actor: c.Actor, Variant: c.Variant, Label: label})
			} else if projectionErr == nil {
				// Go runs this operation before returning to the scheduler.
				// Dropping a switch or a choice can reach a fatal unlock
				// or block on a mutex before a peer gets to release it.
				_, n := ref.Offer(state, c.Actor)
				if len(route) == 0 || route[len(route)-1].Actor != c.Actor || n != 1 {
					site := exec.view(state).actors[c.Actor].site()
					projectionErr = fmt.Errorf("schedtest: native projection cannot schedule actor %d at %s", c.Actor, site)
				}
			}
			last = resume(state, c)
			return last
		}
		// The same failure can come from an actor or the sequential
		// specification. Keep the phase even if the spec panics.
		var referenceTerminal bool
		if finish != nil {
			check := ref.Terminal
			ref.Terminal = func(state ModelState) error {
				referenceTerminal = true
				err := check(state)
				referenceTerminal = err != nil
				return err
			}
		}
		r := search.NewReplay(ref, search.ReplayLimits(f))
		result.Reference = r.Run(f.Reproducer())
		if checkingProgress && r.Due && r.Open {
			return result, fmt.Errorf("schedtest: native projection cannot verify that actors stutter forever")
		}
		same, err := sameOutcome(cause, result.Reference)
		if err != nil {
			return result, err
		}
		if !same {
			return result, fmt.Errorf("schedtest: full-copy replay disagrees with model: %v", result.Reference)
		}
		if reason, ok := payload.(fatalUnlock); ok {
			return result, fmt.Errorf("schedtest: native projection would cause a fatal error: %s", reason)
		}
		origin := search.ActorPanic
		if check, ok := payload.(projectedCheckPanic); ok {
			origin, payload = search.CallbackPanic, check.value
		}
		if assertion, ok := payload.(projectedAssertion); ok {
			origin, payload = search.ActorAssertion, Violation(assertion)
		}
		if fault, ok := payload.(projectedTypes); ok && fault.unsupported != nil {
			return result, fmt.Errorf("schedtest: native projection cannot compare runtime type %s", fault.unsupported)
		}
		if typed, ok := payload.(typedPanic); ok && !projectable(typed.typ, false) {
			return result, fmt.Errorf("schedtest: native projection cannot compare panic payload of type %s", typed.typ)
		}
		if projectionErr != nil {
			return result, projectionErr
		}
		if len(route) == 0 {
			return result, fmt.Errorf("schedtest: no visible native step")
		}
		// An invariant can fail between two operations that share a
		// native step. Go would run the rest of the step unchecked.
		for id, actor := range exec.view(last).actors {
			if !actor.started || len(actor.frames) == 0 {
				continue
			}
			// A running actor loses its offer before executing the step.
			// Only a projected panic or Fatal can stop Go inside it.
			if actor.variants == 0 {
				if payload != nil {
					continue
				}
			} else if _, visible := exec.nativeStep(last, id); visible {
				continue
			}
			return result, fmt.Errorf("schedtest: native projection cannot stop actor %d at %s", id, actor.site())
		}
		if err := exec.checkNativeDefers(last); err != nil {
			return result, err
		}
		replay, err := native.ReplayRoute(t, setup, route, finish)
		result.Schedule, result.Native = replay.Schedule, replay.Failure
		if err != nil {
			return result, err
		}
		if replay.Terminal != referenceTerminal {
			return result, nil
		}
		p, panicked := search.Find[*search.PanicFailure](result.Native)
		if panicked && p.Origin == search.CleanupPanic {
			return result, nil
		}
		if panicked && payload != nil {
			if p.Origin != origin {
				return result, nil
			}
			switch want := payload.(type) {
			case typedPanic:
				result.Reproduced = want.matches(p.Payload)
			case projectedTypes:
				result.Reproduced = want.matches(p.Raw)
			case projectedBounds:
				result.Reproduced = want.matches(p.Raw)
			case errorPayload:
				var err error
				// p.value can be the diagnostic wrapper from sound.
				actual, _ := p.Payload.(error)
				result.Reproduced, err = want.matches(actual, len(replacements) != 0)
				if err != nil {
					return result, err
				}
			default:
				result.Reproduced = payload == p.Payload
			}
		} else {
			result.Reproduced, err = sameOutcome(cause, result.Native)
			return result, err
		}
		return result, nil
	}
}

// checkNativeDefers runs the cleanup that native actors perform on
// panic or cancellation. The model can stop at an unrecoverable panic
// or leave a peer parked at Step, with a fatal unlock still pending.
func (p *modelExecution) checkNativeDefers(last ModelState) error {
	// An actor that failed inside its step unwinds before the scheduler
	// cancels peers parked at explicit gates. Scheduler.stop releases those in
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
		for range search.DefaultMaxSteps {
			t.variants = 0
			v := executor{image: cleanup, t: t}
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
func sameOutcome(want, got error) (bool, error) {
	if got == nil {
		return false, nil
	}
	if failure, ok := search.Find[*Failure](got); ok {
		got = search.ReportCause(failure)
	}
	// Both runs call the sequential specification in Go. Compare the
	// recovered values before either is normalized for the model.
	if p, ok := search.Find[*search.PanicFailure](want); ok {
		q, both := search.Find[*search.PanicFailure](got)
		if !both || p.Origin != q.Origin {
			return false, nil
		}
		return search.ComparePanics(p.Raw, q.Raw)
	}
	if _, ok := search.Find[*search.PanicFailure](got); ok {
		// Projected actor assertions carry their own origin. A plain
		// Violation here is an invariant, even if an actor used its text.
		return false, nil
	}
	return search.FailureSignature(want) == search.FailureSignature(got) && search.SamePanicType(want, got), nil
}

// A fatalUnlock is a matchable model fault, but Go would terminate the
// process before a native actor could report it.
type fatalUnlock string

// Keep the modeled error tree. A wrapper can have the same type and
// message as another wrapper with a different cause.
type errorPayload struct {
	image *image
	word  int64
}

func (e errorPayload) sentinel(x int64) error {
	switch x {
	case canceled:
		return context.Canceled
	case deadlineExceeded:
		return context.DeadlineExceeded
	case osDeadlineExceeded:
		return os.ErrDeadlineExceeded
	}
	for g, id := range e.image.sentinels {
		if id == x {
			return search.HostSentinels[g.Pkg.Pkg.Path()+"."+g.Name()]
		}
	}
	return nil
}

func (e errorPayload) matches(actual error, replaced bool) (match bool, err error) {
	defer search.CatchPanic(&err)
	v := executor{image: e.image}
	native := make(map[int64]error)
	matched := make(map[error]bool)
	var fresh bool
	var equal func(int64, error) bool
	equal = func(x int64, got error) bool {
		if x == 0 || got == nil {
			return x == 0 && got == nil
		}
		if kindOf(x) == wordBox {
			typed := typedPanic{v.modelExecution, v.dynamicType(x), v.values[-stackBase-x][1]}
			if !projectable(typed.typ, false) {
				err = fmt.Errorf("schedtest: native projection cannot compare wrapped panic payload of type %s", typed.typ)
				return false
			}
			return typed.matches(got)
		}
		if v.builtinErrorType(x) != reflect.TypeOf(got) {
			return false
		}
		// errors.New("EOF") has the same type and text as io.EOF.
		// Check identity on either side, also inside wrappers and joins.
		if kindOf(x) == wordSentinel {
			want := e.sentinel(x)
			if want == nil {
				err = fmt.Errorf("schedtest: native projection cannot compare a package error without its native identity")
				return false
			}
			return got == want //nolint:errorlint // Only the sentinel itself matches.
		}
		if reflect.TypeOf(got) == plainErrorType {
			fresh = true
			if got == context.Canceled { //nolint:errorlint // Check identity, not wrapping.
				return false
			}
			for _, known := range search.HostSentinels {
				if got == known { //nolint:errorlint // Check identity, not wrapping.
					return false
				}
			}
		}
		// Every remaining node is a built-in error pointer. Unwrap
		// exposes sharing even when all messages and types agree.
		if seen, ok := native[x]; ok {
			return seen == got //nolint:errorlint // The same node must recur.
		}
		if matched[got] {
			return false
		}
		native[x], matched[got] = got, true
		if n := v.joinSize(x); n > 0 {
			children := got.(interface{ Unwrap() []error }).Unwrap() //nolint:errorlint // Checked the exact type above.
			if int64(len(children)) != n {
				return false
			}
			for i, child := range children {
				if !equal(v.Load(errorTag-x+2+int64(i)), child) {
					return false
				}
			}
			return true
		}
		if v.leafText(x) != got.Error() {
			return false
		}
		return reflect.TypeOf(got) != wrappedErrorType || equal(v.Load(errorTag-x+2), errors.Unwrap(got))
	}
	match = equal(e.word, actual)
	if match && fresh && replaced {
		// Native code can read a private sentinel the replacement never
		// saw. Reflection cannot distinguish it from a fresh error.
		// Analyze the original setup (the first function visited) once.
		a, issue := analyze(v.functions[0], ModelConfig{})
		if issue != nil {
			return false, fmt.Errorf("schedtest: native projection cannot establish error identity: %w", issue)
		}
		for g := range a.fixedErrors {
			if e.sentinel(v.sentinel(g)) == nil {
				return false, fmt.Errorf("schedtest: native projection cannot verify error identity because Go can read %s at %s", g, g.Pkg.Prog.Fset.Position(g.Pos()))
			}
		}
	}
	return match, err
}

// The runtime does not export its bounds error type. Obtain its identity
// from Go and refuse to match if the runtime changes the layout we know.
var nativeBoundsType = sync.OnceValue(func() (typ reflect.Type) {
	defer func() { typ = reflect.TypeOf(recover()) }()
	var empty []byte
	_ = empty[0]
	return nil
})

// projectedBounds keeps fields that Error omits, including the length
// for negative indices. The codes follow internal/abi.BoundsErrorCode.
type projectedBounds struct {
	index       indexBound
	limit, code int64
}

func (b projectedBounds) matches(value any) bool {
	v := reflect.ValueOf(value)
	if v.Kind() != reflect.Struct || v.Type() != nativeBoundsType() || v.NumField() != 4 {
		return false
	}
	x, y := v.FieldByName("x"), v.FieldByName("y")
	signed, code := v.FieldByName("signed"), v.FieldByName("code")
	return x.Kind() == reflect.Int64 && y.Kind() == reflect.Int && signed.Kind() == reflect.Bool && code.Kind() == reflect.Uint8 &&
		x.Int() == b.index.x && y.Int() == b.limit && signed.Bool() != b.index.unsigned && int64(code.Uint()) == b.code
}

// typedPanic keeps a packed value until replay provides the native type.
// The history decoder handles the same scalar, struct and array layouts.
type typedPanic struct {
	modelExecution *modelExecution
	typ            types.Type
	word           int64
}

func (p typedPanic) matches(value any) bool {
	if !p.modelExecution.sameType(p.typ, reflect.TypeOf(value)) {
		return false
	}
	want := reflect.New(reflect.TypeOf(value)).Elem()
	p.modelExecution.unpackOperation(want, p.word)
	return want.Interface() == value
}

// Reflection omits the enclosing function of local declarations. A
// package type is ambiguous too if a local type can hide it in Go.
func shadowedType(scope *types.Scope, obj *types.TypeName) bool {
	for i := range scope.NumChildren() {
		child := scope.Child(i)
		if other, ok := child.Lookup(obj.Name()).(*types.TypeName); ok && !other.IsAlias() {
			if _, named := other.Type().(*types.Named); named && other != obj {
				return true
			}
		}
		if shadowedType(child, obj) {
			return true
		}
	}
	return false
}

// projectable accepts only values the history decoder can reconstruct.
// A type argument only contributes its name. Following a named argument's
// underlying type would loop for T struct{ Field Tag[T] }.
func projectable(t types.Type, nameOnly bool) bool {
	if n, ok := types.Unalias(t).(*types.Named); ok {
		obj := n.Origin().Obj()
		if pkg := obj.Pkg(); pkg != nil && (obj.Parent() != pkg.Scope() || shadowedType(pkg.Scope(), obj)) {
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
func (p *modelExecution) sameType(t types.Type, actual reflect.Type) bool {
	if actual == nil {
		return false
	}
	if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj().Pkg() != nil {
		if n.Obj().Pkg().Path() != actual.PkgPath() || p.runtimeIdentifier(n) != actual.Name() {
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

func (v *executor) panicPayload(t types.Type, x int64) any {
	if assertionPointer(t) {
		if x == 0 {
			return (*runtime.TypeAssertionError)(nil)
		}
		if v.Load(x) == 0 {
			return runtime.TypeAssertionError{}
		}
		e := v.assertions[v.Load(x)-1]
		return v.projectTypes(e.from, e.concrete, e.to)
	}
	if panicNilPointer(t) {
		if x == 0 {
			return (*runtime.PanicNilError)(nil)
		}
		return search.RuntimeError(new(runtime.PanicNilError).Error())
	}
	return typedPanic{v.modelExecution, t, x}
}

// A check and an actor can panic with the same value at the same step.
type projectedCheckPanic struct{ value any }
type projectedAssertion string

func (v *executor) projectPayload(value any) {
	if v.runsIn(inInvariant) {
		value = projectedCheckPanic{value}
	}
	*v.projectedPanic = value
}

// projectPanic records the value that escaped a deferred call or interface.
func (v *executor) projectPanic(x int64) {
	if v.projectedPanic == nil {
		return
	}
	switch kindOf(x) {
	case wordError, wordSentinel:
		v.projectPayload(errorPayload{v.image, x})
	case wordContext:
		switch x {
		case backgroundContext:
			v.projectPayload(context.Background())
		case todoContext:
			v.projectPayload(context.TODO())
		default:
			// Derived contexts carry state that projectable rejects.
			v.projectPayload(v.panicPayload(v.dynamicType(x), x))
		}
	case wordBox:
		box := v.values[-stackBase-x]
		switch box[0] {
		case v.boundsError:
			fields := v.values[box[1]]
			v.projectPayload(projectedBounds{indexBound{fields[1], fields[3] != 0}, fields[2], fields[4]})
		case v.unhashableError:
			table := v.values[box[1]][1]
			v.projectPayload(v.projectTypes(nil, v.tables[table-1].typ, nil))
		case v.runtimeError, v.plainError:
			v.projectPayload(search.RuntimeError(v.text[box[1]]))
		default:
			v.projectPayload(v.panicPayload(v.dynamicType(x), box[1]))
		}
	default:
		panic(modelruntime.Limitation("cannot project panic payload"))
	}
}

//go:build schedtest_ssa

package schedtest

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// The private build tag exposes bindings only to generated test files.
type Binding = compiledSite

type compiledSite struct {
	file         string
	source       string
	line, offset int
	unchanged    bool
	inputs       int
	linear       bool
	features     frameFeatures
	plan         NativeProjection
	snapshot     specialization
	reason       error
}

// The internal and external test packages each supply at most one lookup.
type setupLookup func(file string, line int, variant string, literal, shared bool) (Binding, string)

var setupLookups []setupLookup

func LinkSetups(find setupLookup) {
	setupLookups = append(setupLookups, find)
}

func findSetup(file string, line int, key selection) (compiledSite, bool) {
	var site compiledSite
	for _, find := range setupLookups {
		s, path := find(file, line, key.variant, key.literal, key.shared)
		if path == "" {
			continue
		}
		if site.file != "" {
			return AmbiguousSetup(), true
		}
		s.file, s.line = path, line
		if s.source == "" {
			s.source = file
		}
		site = s
	}
	return site, site.file != ""
}

// From preserves both spellings of the original file when a directive
// gave the setup a different runtime address.
func (s compiledSite) From(file, path, absolute string) Binding {
	s.source = path
	if filepath.IsAbs(file) {
		s.source = absolute
	}
	return s
}

func Managed(offset, inputs int, linear bool) Binding {
	return compiledSite{offset: offset, inputs: inputs, linear: linear}
}

func Unchanged() Binding { return compiledSite{unchanged: true} }

var errAmbiguousSetup = errors.New("put each scenario on its own line")

func AmbiguousSetup() Binding { return compiledSite{reason: errAmbiguousSetup} }

func Rejected(reason string, limited bool) Binding {
	if limited {
		return compiledSite{reason: Limitation(reason)}
	}
	return compiledSite{reason: errors.New(reason)}
}

const compiledChild = true

// Resolve source identity and choose a layout once for both Compile and
// Check. Every setup has managed frames. A typed layout is an optional
// optimization that must preserve limits and all requested observations.
func (cfg ModelConfig) bindScenario(setup any, input *compiledCase) (frameBinding, error) {
	v, err := sourceConfig(cfg)
	if err != nil {
		return frameBinding{}, err
	}
	site, err := lookupCompiledSite(setup, cfg.SharedMemory, v.id)
	if err != nil {
		return frameBinding{}, err
	}
	if site.linear != (input != nil && len(input.history) > 0) {
		return frameBinding{}, fmt.Errorf("schedtest: incompatible history setup")
	}
	if cfg.Goroutines != 0 || cfg.MaxCallDepth != 0 || cfg.MaxHeapWords != 0 || cfg.MaxInstructions != 0 || cfg.ReusePools {
		site.snapshot = nil
	}
	if site.snapshot != nil {
		// Native projection and history can bind managed frames after
		// Compile returns. Even empty maps can change in the meantime.
		v.freeze()
		v.config.Mode, v.config.SharedMemory = cfg.Mode, cfg.SharedMemory
		cfg = v.config
	}
	return frameBinding{compiledSite: site, cfg: cfg, setup: setup, input: input, variant: v.id}, nil
}

func (cfg ModelConfig) compileScenario(setup any, input *compiledCase, check modeCheck) (search.Machine[ModelState], error) {
	b, err := cfg.bindScenario(setup, input)
	if err != nil {
		return search.Machine[ModelState]{}, err
	}
	return b.machine(check)
}

func (b frameBinding) machine(check modeCheck) (search.Machine[ModelState], error) {
	if b.snapshot == nil {
		return b.managed(check)
	}
	if check != nil {
		if _, err := b.managed(check); err != nil {
			return search.Machine[ModelState]{}, err
		}
	}
	return b.snapshot.machine(b)
}

func (cfg ModelConfig) checkScenario(t testing.TB, setup any, input *compiledCase, opts Options) Stats {
	t.Helper()
	b, err := cfg.bindScenario(setup, input)
	if err != nil {
		t.Fatal(err)
	}
	check := crossCheck()
	if b.snapshot != nil && cfg.Mode == ModelOptimized && check == nil && !opts.NeedsSnapshotIDs() {
		return b.snapshot.search(t, b, opts)
	}
	m, err := b.machine(check)
	return checkMachine(t, m, err, opts)
}

// A factory owns only its typed constructor. Each use supplies the
// source offset, observer requirements and replay plan for that setup.
func (s compiledSite) At(offset int, features frameFeatures, plan NativeProjection) Binding {
	s.offset, s.features, s.plan = offset, features, plan
	return s
}

// A specialized factory keeps its concrete snapshot type until a caller
// needs state IDs. Both entry points construct a fresh machine per use.
type specialization interface {
	machine(frameBinding) (search.Machine[ModelState], error)
	search(testing.TB, frameBinding, Options) Stats
}

type typedFactory[S comparable] func(*frameBinding) (search.Machine[S], error)

// Prepare the typed machine once for either entry point. The second
// result reports whether reductions need the managed access records.
func (f typedFactory[S]) prepare(b *frameBinding) (search.Machine[S], bool, error) {
	src, err := f(b)
	if err != nil {
		return src, false, err
	}
	search.EditExecution(&src).Steps = b.scheduling()
	// SharedMemory adds implicit steps even to plain loads and stores.
	if src.History == nil && (b.cfg.SharedMemory || b.features&implicitSteps != 0) {
		src.History = b.managedHistory
	}
	return src, b.cfg.Mode == ModelOptimized && needsManagedReductions(b, &src), nil
}

func (f typedFactory[S]) machine(b frameBinding) (search.Machine[ModelState], error) {
	src, managed, err := f.prepare(&b)
	if err != nil {
		return search.Machine[ModelState]{}, err
	}
	if managed {
		return bindManagedReductions(&b, src)
	}
	m, err := search.IndexTypedSnapshots(src, b.cfg.Mode)
	if err != nil {
		return m, err
	}
	var setup func(*Scenario)
	if b.input != nil {
		setup = b.input.native(b.plan.Invariant)
	} else {
		setup = b.setup.(func(*Scenario))
	}
	search.Bind(&m).Native = b.compiledNative(m, setup)
	return m, nil
}

func (f typedFactory[S]) search(t testing.TB, b frameBinding, opts Options) Stats {
	t.Helper()
	src, managed, err := f.prepare(&b)
	if managed && opts.RequestsReductions() {
		m, err := bindManagedReductions(&b, src)
		return checkMachine(t, m, err, opts)
	}
	return checkMachine(t, src, err, opts)
}

func SnapshotFactory[S comparable](build func() search.Machine[S]) Binding {
	return compiledSite{snapshot: typedFactory[S](func(*frameBinding) (search.Machine[S], error) {
		return build(), nil
	})}
}

func CaseFactory[C any, S comparable](build func(C) (search.Machine[S], error)) Binding {
	return compiledSite{inputs: 1, snapshot: typedFactory[S](func(b *frameBinding) (search.Machine[S], error) {
		x, ok := caseArgument[C](b.input)
		if !ok {
			return search.Machine[S]{}, fmt.Errorf("schedtest: %s:%d: incompatible case input", b.file, b.line)
		}
		if v := reflect.ValueOf(x); v.Kind() == reflect.Pointer && v.IsNil() {
			return search.Machine[S]{}, fmt.Errorf("schedtest: %s:%d: nil case input", b.file, b.line)
		}
		return build(x)
	})}
}

// A local type has no name at package scope. Require its underlying
// layout to match the generated parameter exactly. Conversion alone
// could truncate a number or ignore struct tags.
func caseArgument[C any](input *compiledCase) (C, bool) {
	var zero C
	if input == nil || input.value == nil {
		return zero, false
	}
	if x, ok := input.value.(C); ok {
		return x, true
	}
	v := reflect.ValueOf(input.value)
	from, to := v.Type(), reflect.TypeFor[C]()
	if from.Kind() == reflect.Pointer && to.Kind() == reflect.Pointer {
		from, to = from.Elem(), to.Elem()
	}
	if !v.CanConvert(reflect.TypeFor[C]()) || from.Kind() != to.Kind() {
		return zero, false
	}
	switch to.Kind() {
	case reflect.Struct:
		if to.Name() != "" || !from.AssignableTo(to) {
			return zero, false
		}
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if to.PkgPath() != "" {
			return zero, false
		}
	default:
		return zero, false
	}
	return v.Convert(reflect.TypeFor[C]()).Interface().(C), true
}

func lookupCompiledSite(setup any, shared bool, variant string) (compiledSite, error) {
	if err := search.CheckPanicNil(); err != nil {
		return compiledSite{}, err
	}
	v := reflect.ValueOf(setup)
	if v.IsNil() {
		return compiledSite{}, fmt.Errorf("schedtest: missing scenario")
	}
	fn := runtime.FuncForPC(v.Pointer())
	if err := checkSetupForm(fn); err != nil {
		return compiledSite{}, err
	}
	file, line := fn.FileLine(fn.Entry())
	// A line directive can place a named declaration and a literal at
	// the same position. Literals carry their enclosing function in
	// the runtime symbol, including literals in a package initializer.
	literal := strings.Contains(functionName(fn.Name()), ".")
	file = filepath.Clean(file)
	// Owner filtering can leave only one of two colliding declarations
	// in the variant. Check the unfiltered address before dispatch.
	// Other analysis errors may be resolved by the source edit itself.
	key := selection{literal: literal}
	site, ok := findSetup(file, line, key)
	if variant != "" && ok && !errors.Is(site.reason, errAmbiguousSetup) {
		edited := selection{variant, literal, shared}
		if override, found := findSetup(file, line, edited); override.unchanged {
			variant = "" // Select the ordinary layout below.
		} else {
			site, ok = override, found
		}
	}
	if !ok {
		if variant != "" {
			return compiledSite{}, fmt.Errorf("schedtest: %s:%d: undeclared source variant, include the config in RunWithVariants", file, line)
		}
		return compiledSite{}, fmt.Errorf("schedtest: %s:%d: no compiled scenario", file, line)
	}
	if site.reason != nil {
		return compiledSite{}, fmt.Errorf("schedtest: %s:%d: %w", file, line, site.reason)
	}
	if site.inputs != v.Type().NumIn()-1 {
		return compiledSite{}, fmt.Errorf("schedtest: %s:%d: incompatible compiled scenario", file, line)
	}
	if shared && variant == "" {
		// Check the ordinary setup first. Its ambiguity and
		// signature checks apply even if only one variant compiled.
		key.shared = true
		site, ok = findSetup(file, line, key)
		if !ok {
			return compiledSite{}, fmt.Errorf("schedtest: %s:%d: no SharedMemory variant", file, line)
		}
		if site.reason != nil {
			return compiledSite{}, fmt.Errorf("schedtest: %s:%d: SharedMemory: %w", file, line, site.reason)
		}
	}
	return site, nil
}

func PredicateMisuse(site, reason string) {
	panic(search.Misuse(site + ": " + reason))
}

type ModelTime = modelTime

func ModelNow(now int64) ModelTime { return modelNow(now) }

const LastClock = lastClock
const MaxText = maxText

// CheckChoiceCount checks the argument before the actor parks. An
// invalid count is API misuse, not a blocked offer or a user panic.
func CheckChoiceCount(n int, site string) int {
	if n < 1 {
		panic(search.Misuse(site + ": invalid choice count"))
	}
	return n
}

type ModelPanic = search.ModelPanic

func NewModelPanic(text, typ string) ModelPanic { return search.ModelPanic{Fault(text), typ} }

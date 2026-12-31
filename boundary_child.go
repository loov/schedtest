//go:build schedtest_ssa

package schedtest

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/search/visited"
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

func (cfg ModelConfig) compileScenario(setup any, input *compiledCase, check modeCheck) (Machine[ModelState], error) {
	b, err := cfg.bindScenario(setup, input)
	if err != nil {
		return Machine[ModelState]{}, err
	}
	return b.machine(check)
}

func (b frameBinding) machine(check modeCheck) (Machine[ModelState], error) {
	if b.snapshot == nil {
		return b.managed(check)
	}
	if check != nil {
		if _, err := b.managed(check); err != nil {
			return Machine[ModelState]{}, err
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
	if b.snapshot != nil && cfg.Mode == ModelOptimized && check == nil && !opts.needsSnapshotIDs() {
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
	machine(frameBinding) (Machine[ModelState], error)
	search(testing.TB, frameBinding, Options) Stats
}

type typedFactory[S comparable] func(*frameBinding) (Machine[S], error)

// Prepare the typed machine once for either entry point. The second
// result reports whether reductions need the managed access records.
func (f typedFactory[S]) prepare(b *frameBinding) (Machine[S], bool, error) {
	src, err := f(b)
	if err != nil {
		return src, false, err
	}
	src.editExecution().steps = b.scheduling()
	// SharedMemory adds implicit steps even to plain loads and stores.
	if src.History == nil && (b.cfg.SharedMemory || b.features&implicitSteps != 0) {
		src.History = b.managedHistory
	}
	return src, b.cfg.Mode == ModelOptimized && needsManagedReductions(b, &src), nil
}

func (f typedFactory[S]) machine(b frameBinding) (Machine[ModelState], error) {
	src, managed, err := f.prepare(&b)
	if err != nil {
		return Machine[ModelState]{}, err
	}
	if managed {
		return bindManagedReductions(&b, src)
	}
	m, err := indexTypedSnapshots(src, b.cfg.Mode)
	if err != nil {
		return m, err
	}
	var setup func(*Scenario)
	if b.input != nil {
		setup = b.input.native(b.plan.Invariant)
	} else {
		setup = b.setup.(func(*Scenario))
	}
	m.native = b.compiledNative(m, setup)
	return m, nil
}

func (f typedFactory[S]) search(t testing.TB, b frameBinding, opts Options) Stats {
	t.Helper()
	src, managed, err := f.prepare(&b)
	if managed && opts.requestsReductions() {
		m, err := bindManagedReductions(&b, src)
		return checkMachine(t, m, err, opts)
	}
	return checkMachine(t, src, err, opts)
}

func SnapshotFactory[S comparable](build func() Machine[S]) Binding {
	return compiledSite{snapshot: typedFactory[S](func(*frameBinding) (Machine[S], error) {
		return build(), nil
	})}
}

func CaseFactory[C any, S comparable](build func(C) (Machine[S], error)) Binding {
	return compiledSite{inputs: 1, snapshot: typedFactory[S](func(b *frameBinding) (Machine[S], error) {
		x, ok := caseArgument[C](b.input)
		if !ok {
			return Machine[S]{}, fmt.Errorf("schedtest: %s:%d: incompatible case input", b.file, b.line)
		}
		if v := reflect.ValueOf(x); v.Kind() == reflect.Pointer && v.IsNil() {
			return Machine[S]{}, fmt.Errorf("schedtest: %s:%d: nil case input", b.file, b.line)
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
	if err := checkPanicNil(); err != nil {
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
	panic(misuse(site + ": " + reason))
}

type ModelTime = modelTime

func ModelNow(now int64) ModelTime { return modelNow(now) }

const LastClock = lastClock
const MaxText = maxText

// CheckChoiceCount checks the argument before the actor parks. An
// invalid count is API misuse, not a blocked offer or a user panic.
func CheckChoiceCount(n int, site string) int {
	if n < 1 {
		panic(misuse(site + ": invalid choice count"))
	}
	return n
}

// BindLanes records the original declaration independently of
// which rows the generated search can actually merge.
func BindLanes[S comparable](m *Machine[S], first, count int, transfers func(S, int, func(int, int, int)), pinned func(*S) bool) {
	g := actorRange{first, count}
	if l := m.compiledLanes; l != nil {
		// Only ordinary groups can have more than one declaration.
		if transfers != nil || pinned != nil || l.transfers != nil || l.orbit != nil {
			panic("multiple indexed lane groups")
		}
		l.groups = append(l.groups, g)
		return
	}
	l := &laneVerification[S]{groups: []actorRange{g}, transfers: transfers}
	m.compiledLanes = l
	if pinned != nil {
		orbit := m.Canonical
		l.orbit = orbit
		m.Canonical = func(s S) S {
			if pinned(&s) {
				return s
			}
			return orbit(s)
		}
		l.pinned = m.Canonical
	}
}

// BindEntry takes the compiler's proof that the actor's first step
// only moves its private PC. The proof covers the generated callbacks
// and initial state. Without it, explore the full graph.
func BindEntry[S comparable](m *Machine[S], independent func(int) bool) {
	if independent == nil {
		m.entry = func(Machine[S]) ([]Choice, func(S) bool) { return nil, nil }
		return
	}
	original := *m
	m.entry = func(current Machine[S]) ([]Choice, func(S) bool) {
		if !current.unchanged(&original, inEntry) {
			return nil, nil
		}
		var prefix []Choice
		for id := range current.Actors {
			if independent(id) {
				label, _ := current.Offer(current.Initial, id)
				prefix = append(prefix, Choice{Actor: id, Label: label})
			}
		}
		return prefix, nil
	}
}

type ModelPanic = modelPanic

func NewModelPanic(text, typ string) ModelPanic { return modelPanic{Fault(text), typ} }

// Managed frames and ordinary machines leave this nil. Keep the typed
// search and script bindings out of the copies made by every Explore.
type compiledExecution[S comparable] = *executionData[S]

type executionData[S comparable] struct {
	workspace        *visited.Scratch[S]
	steps            command.Scheduling
	mode             ModelMode
	typed            searchMethods
	explicitExchange bool
	compact          func(Machine[S]) searchMethods
	responses        []Response[S]
	bindings         compiledScript[S]
}

func (e *executionData[S]) scratch() *visited.Scratch[S] {
	if e == nil {
		return nil
	}
	return e.workspace
}

func (e *executionData[S]) scheduling() command.Scheduling {
	if e == nil || e.steps == "" {
		return command.Machine
	}
	return e.steps
}

func (e *executionData[S]) specialized() bool { return e != nil && e.typed != nil }

func (e *executionData[S]) reference() bool {
	return e != nil && (e.mode == ModelReference || e.mode == ModelCompare)
}

func (e *executionData[S]) script() *compiledScript[S] {
	if e == nil {
		return nil
	}
	return &e.bindings
}

// Machines are values. Rebinding one copy must leave existing searches
// and the original machine used for replay unchanged.
func (m *Machine[S]) editExecution() *executionData[S] {
	var next executionData[S]
	if m.execution != nil {
		next = *m.execution
	}
	m.execution = &next
	return &next
}

// BindLabels initializes a typed machine with the active actor names
// for scripts and replay and an empty workspace for repeated searches.
func BindLabels[S comparable](m *Machine[S], labels []string) {
	e := m.editExecution()
	e.bindings.labels = labels
	e.workspace = new(visited.Scratch[S])
}

// BindChoices associates each suspended ChooseNamed with its options.
// Entry, numeric choices and ordinary steps have no option names.
func BindChoices[S comparable](m *Machine[S], options func(S, int) []string) {
	m.editExecution().bindings.options = options
}

func (m *Machine[S]) bindPredicate(name string, holds func(S) bool, cover bool) {
	if b := m.execution.script(); b != nil {
		if b.predicates == nil {
			b.predicates = make(map[string]func(S) bool)
		}
		b.predicates[name] = holds
	}
	if cover {
		m.goals = append(m.goals, goal[S]{name, holds})
	}
}

func BindPredicate[S comparable](m *Machine[S], name string, holds func(S) bool, cover bool) {
	e := m.editExecution()
	e.bindings.predicates = maps.Clone(e.bindings.predicates)
	m.bindPredicate(name, holds, cover)
}

// Both Check and a reusable machine need the same state table as manual
// Resume calls for checkpoints, storage reports and memory limits.
func (opts Options) needsSnapshotIDs() bool {
	return opts.Checkpoint != nil || opts.Storage != nil || opts.MaxBytes != 0
}

// Typed searches merge equal snapshots. Keep reference searches and
// checkpoints on the ID view throughout the campaign.
func (m *Machine[S]) directSearch(opts Options) searchMethods {
	if m.execution == nil {
		return nil
	}
	// Interchangeable installs the same explicit group on the typed
	// machine. Use that declaration in both copied and compact searches.
	if m.model != nil && opts.requestsReductions() && !m.execution.explicitExchange {
		return nil
	}
	if m.execution.reference() || opts.needsSnapshotIDs() {
		return nil
	}
	direct := m.unmodifiedTypedMachine()
	if direct == nil && opts.Compact && m.execution.compact != nil {
		return m.execution.compact(*m)
	}
	return direct
}

func (m *Machine[S]) unmodifiedTypedMachine() searchMethods {
	if m.execution.specialized() && m.unmodifiedCompiledMachine() {
		return m.execution.typed
	}
	return nil
}

// Search shortcuts and native replay both run the original callbacks.
func (m *Machine[S]) unmodifiedCompiledMachine() bool {
	if m.built == nil || m.bound != m.built.bound || !m.unchanged(m.built, inWalk|searchOnly) {
		return false
	}
	// Managed replay refuses response conditions. Typed searches can
	// use them, so also check for edits to the backing array.
	return !m.execution.specialized() || slices.EqualFunc(m.Responses, m.execution.responses, func(a, b Response[S]) bool {
		return a.Name == b.Name && reflect.ValueOf(a.When) == reflect.ValueOf(b.When) && reflect.ValueOf(a.Then) == reflect.ValueOf(b.Then)
	})
}

// Both machines must capture the same Offer and Unstarted at the
// declaration. Only mirror a group when the ID view was still intact.
func (m *Machine[S]) bindExchange(source searchMethods, first, count int) {
	if m.execution.reference() {
		return
	}
	m.editExecution().typed = source.withExchange(first, count)
	m.execution.explicitExchange = true
	built := *m
	built.built = nil
	m.built = &built
}

// Compile returns a Machine[ModelState]. Keep typed states behind
// stable IDs for manual stepping, edits, checkpoints and accounting.
// ModelReference and ModelCompare keep a fresh copy at every prefix,
// even when two choices produce equal snapshots.
func indexTypedSnapshots[S comparable](src Machine[S], mode ModelMode) (Machine[ModelState], error) {
	m := newModelMachine(src.Actors)
	m.execution = &executionData[ModelState]{mode: mode, steps: src.scheduling()}
	load, save, storage := snapshotIDs(src.Initial, mode)
	m.StorageBytes = storage
	m.Offer = func(id ModelState, a int) (string, int) { return src.Offer(load(id), a) }
	m.Resume = func(id ModelState, c Choice) ModelState { return save(src.Resume(load(id), c)) }
	m.Site = func(id ModelState, a int) string { return src.Site(load(id), a) }
	m.Unstarted = func(id ModelState, a int) bool { return src.Unstarted(load(id), a) }
	// Keep the registered names even when a caller replaces Offer
	// or starts the search from another snapshot.
	m.execution.bindings.labels = src.execution.bindings.labels
	if options := src.execution.bindings.options; options != nil {
		m.execution.bindings.options = func(id ModelState, actor int) []string { return options(load(id), actor) }
	}
	for name, test := range src.execution.bindings.predicates {
		m.bindPredicate(name, func(id ModelState) bool { return test(load(id)) }, false)
	}
	for _, g := range src.goals {
		m.goals = append(m.goals, goal[ModelState]{g.name, m.execution.bindings.predicates[g.name]})
	}
	if src.Changes != nil {
		m.Changes = func(before, after ModelState) []Change { return src.Changes(load(before), load(after)) }
	}
	// Match Compile's callable Check even for generated machines that
	// omit the check in their typed search. Callers can wrap it.
	if src.Check == nil {
		m.Check = func(ModelState) error { return nil }
	} else {
		m.Check = func(id ModelState) error {
			// The model records violations only after a step. Generated
			// actors leave their entry PC permanently on the first step,
			// so no transition can return to the setup snapshot.
			if id == 0 {
				return nil
			}
			return src.Check(load(id))
		}
	}
	if src.Eventually != nil {
		m.Eventually = func(id ModelState) bool { return src.Eventually(load(id)) }
	}
	for _, r := range src.Responses {
		m.Responses = append(m.Responses, Response[ModelState]{
			Name: r.Name,
			When: func(id ModelState) bool { return r.When(load(id)) },
			Then: func(id ModelState) bool { return r.Then(load(id)) },
		})
	}
	m.execution.responses = slices.Clone(m.Responses)
	if src.Delay != nil {
		m.Delay = func(id ModelState) time.Duration { return src.Delay(load(id)) }
	}
	if src.Terminal != nil {
		m.Terminal = func(id ModelState) error { return src.Terminal(load(id)) }
	}
	// As in the full-copy model, leave state reductions unbound in
	// reference mode.
	if mode == ModelOptimized {
		if src.ClockAccess != nil {
			m.ClockAccess = func(id ModelState) Access { return src.ClockAccess(load(id)) }
		}
		m.Access = func(id ModelState, a int) Access { return src.Access(load(id), a) }
	}
	if mode == ModelOptimized && src.Canonical != nil {
		m.Canonical = func(id ModelState) ModelState { return save(src.Canonical(load(id))) }
	}
	if mode == ModelOptimized && src.Representative != nil {
		m.Representative = func(id ModelState, a int) bool { return src.Representative(load(id), a) }
	}
	if lanes := src.compiledLanes; mode == ModelOptimized && lanes != nil {
		check := &laneVerification[ModelState]{groups: lanes.groups}
		if lanes.transfers != nil {
			check.transfers = func(id ModelState, actor int, add func(int, int, int)) {
				lanes.transfers(load(id), actor, add)
			}
		}
		if lanes.orbit != nil {
			check.orbit = func(id ModelState) ModelState { return save(lanes.orbit(load(id))) }
			check.pinned = m.Canonical
		}
		m.compiledLanes = check
	}
	if mode == ModelCompare {
		if err := bindComparison(&m, src, load); err != nil {
			return Machine[ModelState]{}, err
		}
	}
	m.execution.typed = src
	original := m
	m.built = &original
	if mode == ModelOptimized && src.Mutation != nil {
		// The journal needs the concrete state. Translate only changes
		// that leave its transitions and layout intact. Check the rest
		// with the same guard as the unedited fast path.
		m.execution.compact = func(current Machine[ModelState]) searchMethods {
			initial, check, terminal := current.Initial, current.Check, current.Terminal
			current.Initial, current.Check, current.Terminal = original.Initial, original.Check, original.Terminal
			edited, ok := current.unmodifiedTypedMachine().(Machine[S])
			if !ok {
				return nil
			}
			edited.Initial = load(initial)
			if reflect.ValueOf(check) != reflect.ValueOf(original.Check) {
				edited.Check = compiledObserver(check, save)
			}
			if reflect.ValueOf(terminal) != reflect.ValueOf(original.Terminal) {
				edited.Terminal = compiledObserver(terminal, save)
			}
			return edited
		}
	}
	if mode == ModelOptimized && src.entry != nil {
		m.entry = func(current Machine[ModelState]) ([]Choice, func(ModelState) bool) {
			if !current.unchanged(&original, inEntry) {
				return nil, nil
			}
			prefix, stable := src.entry(src)
			if stable == nil {
				return prefix, nil
			}
			return prefix, func(id ModelState) bool { return stable(load(id)) }
		}
	}
	return m, nil
}

// Give a replacement callback a stable ID before the journal changes
// the state again. Clearing a callback also disables its pointer view.
func compiledObserver[S comparable](check func(ModelState) error, save func(S) ModelState) func(S) error {
	if check == nil {
		return nil
	}
	return func(s S) error { return check(save(s)) }
}

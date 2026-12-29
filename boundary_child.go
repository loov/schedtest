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
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/command"
)

// The private build tag makes the registration API visible only to
// generated test files. All registrations finish before tests start.
type compiledSite struct {
	file         string
	line, offset int
	unchanged    bool
	inputs       int
	linear       bool
	features     frameFeatures
	compile      func(frameBinding) (Machine[ModelState], error)
	search       func(testing.TB, frameBinding, Options) Stats
	reason       error
}

type compiledAddress struct {
	variant string
	site    literalSite
}

type compiledRegistry map[compiledAddress]compiledSite

var compiledSites, sharedSites = compiledRegistry{}, compiledRegistry{}

func init() {
	compiledCheck = checkCompiled
	compiledSetup = func(cfg ModelConfig, setup any, input *compiledCase) (Machine[ModelState], error) {
		// Interpret requests a runner, not a source variant. Resolve the
		// setup first so an invalid declaration gets the same diagnostic
		// in either binary. A valid setup still requires compiled code.
		source := cfg
		source.Interpret = false
		v, err := sourceConfig(source)
		if err != nil {
			return Machine[ModelState]{}, err
		}
		site, err := lookupCompiled(setup, cfg.SharedMemory, v.id)
		if err != nil {
			return Machine[ModelState]{}, err
		}
		if cfg.Interpret {
			return Machine[ModelState]{}, fmt.Errorf("schedtest: Interpret is unavailable in compiled tests")
		}
		if site.linear != (input != nil && len(input.history) > 0) {
			return Machine[ModelState]{}, fmt.Errorf("schedtest: incompatible history setup")
		}
		if site.compile == nil || cfg.Goroutines != 0 || cfg.MaxCallDepth != 0 || cfg.MaxHeapWords != 0 || cfg.MaxInstructions != 0 || cfg.ReusePools {
			return site.frames(cfg, setup, input)
		}
		// A caller may edit the input or variant after Compile returns.
		// Keep only the selected source for later failure replays.
		replay := v.config
		replay.Mode, replay.SharedMemory = cfg.Mode, cfg.SharedMemory
		replay.Replace = maps.Clone(replay.Replace)
		for file, data := range replay.Overlay {
			replay.Overlay[file] = slices.Clone(data)
		}
		return site.compile(frameBinding{site, replay, setup, input, v.id != ""})
	}
}

func RegisterSSA[S comparable](variant, file string, line, offset int, features frameFeatures, build func() Machine[S], plan SSANativeProjection) {
	compiledSites.add(variant, file, line, compiledSite{offset: offset, features: features,
		compile: func(b frameBinding) (Machine[ModelState], error) {
			return fixedView(b, build(), plan)
		},
		search: func(t testing.TB, b frameBinding, opts Options) Stats {
			t.Helper()
			src := build()
			if opts.accountSnapshots() || opts.frameReductions() && needsFrameReductions(b, &src) {
				m, err := fixedView(b, src, plan)
				if err != nil {
					t.Fatal(err)
				}
				return m.Search(t, opts)
			}
			bindFrameHistory(b, &src)
			src.editExecution().steps = command.Model
			return src.Search(t, opts)
		},
	})
}

func RegisterSharedSSA[S comparable](variant, file string, line, offset int, features frameFeatures, build func() Machine[S]) {
	sharedSites.add(variant, file, line, compiledSite{offset: offset, features: features,
		compile: func(b frameBinding) (Machine[ModelState], error) {
			return fixedView(b, build(), sharedProjection(file, line))
		},
	})
}

// RegisterCaseSSA binds each input to a fresh initial state. Only the
// factory is shared across calls, even for concurrent table subtests.
func RegisterCaseSSA[C any, S comparable](variant, file string, line, offset int, features frameFeatures, build func(C) (Machine[S], error), plan SSANativeProjection) {
	compiledSites.add(variant, file, line, caseSite(file, line, offset, features, build, plan))
}

func RegisterSharedCaseSSA[C any, S comparable](variant, file string, line, offset int, features frameFeatures, build func(C) (Machine[S], error)) {
	sharedSites.add(variant, file, line, caseSite(file, line, offset, features, build, sharedProjection(file, line)))
}

func sharedProjection(file string, line int) SSANativeProjection {
	return SSANativeProjection{Reject: fmt.Sprintf("%s:%d: native projection does not support SharedMemory", file, line)}
}

func caseSite[C any, S comparable](file string, line, offset int, features frameFeatures, build func(C) (Machine[S], error), plan SSANativeProjection) compiledSite {
	return compiledSite{inputs: 1, offset: offset, features: features,
		compile: func(b frameBinding) (Machine[ModelState], error) {
			x, ok := caseArgument[C](b.input)
			if !ok {
				return Machine[ModelState]{}, fmt.Errorf("schedtest: %s:%d: incompatible case input", file, line)
			}
			if v := reflect.ValueOf(x); v.Kind() == reflect.Pointer && v.IsNil() {
				return Machine[ModelState]{}, fmt.Errorf("schedtest: %s:%d: nil case input", file, line)
			}
			m, err := build(x)
			if err != nil {
				return Machine[ModelState]{}, err
			}
			return fixedView(b, m, plan)
		},
	}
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

// Defer the lookup until all generated files have registered. A later
// registration on the same line can still make the ordinary site ambiguous.
func RegisterUnchangedSSA(variant, file string, line int) {
	compiledSites.add(variant, file, line, compiledSite{unchanged: true})
}

func RejectSSA(variant, file string, line int, reason string, shared, limited bool) {
	sites := compiledSites
	if shared {
		sites = sharedSites
	}
	err := errors.New(reason)
	if limited {
		err = Limitation(reason)
	}
	sites.add(variant, file, line, compiledSite{reason: err})
}

func (r compiledRegistry) add(variant, file string, line int, s compiledSite) {
	r.addSource(variant, file, filepath.Join(startDir, filepath.Base(file)), line, s)
}

func (r compiledRegistry) addSource(variant, file, source string, line int, s compiledSite) {
	// With -trimpath, FileLine reports an import path instead of
	// the package directory. Preserve the package in either key.
	s.file, s.line = file, line
	for _, source := range []string{file, source} {
		key := compiledAddress{variant, literalSite{source, line, 1}}
		if _, duplicate := r[key]; duplicate {
			s = compiledSite{reason: errors.New("put each scenario on its own line")}
		}
		r[key] = s
	}
}

// RegisterSSAImport binds a declaration in a dependency under both
// runtime spellings. Its basename can also occur in the test package.
func RegisterSSAImport(variant, file, source string, line, offset, inputs int, linear, shared bool, reason string, limited bool) {
	sites := compiledSites
	if shared {
		sites = sharedSites
	}
	site := compiledSite{inputs: inputs, linear: linear, offset: offset}
	if reason != "" {
		site.reason = errors.New(reason)
		if limited {
			site.reason = Limitation(reason)
		}
	}
	sites.addSource(variant, file, source, line, site)
}

func checkCompiled(t testing.TB, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	site, err := lookupCompiled(setup, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if site.search == nil {
		return ModelConfig{}.Check(t, setup, opts)
	}
	t.Log("schedtest: compiled SSA runner")
	return site.search(t, frameBinding{compiledSite: site, setup: setup}, opts)
}

func lookupCompiled(setup any, shared bool, variant string) (compiledSite, error) {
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
	key := compiledAddress{variant, literalSite{filepath.Clean(file), line, 1}}
	registry := compiledSites
	if shared && variant != "" {
		registry = sharedSites
	}
	site, ok := registry[key]
	if site.unchanged {
		key.variant = ""
		site, ok = registry[key]
	}
	if !ok {
		if variant != "" {
			return compiledSite{}, fmt.Errorf("schedtest: %s:%d: undeclared source variant, include the config in RunTestWithVariants", file, line)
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
		// Check the ordinary registration first. Its ambiguity and
		// signature checks apply even if only one variant compiled.
		site, ok = sharedSites[key]
		if !ok {
			return compiledSite{}, fmt.Errorf("schedtest: %s:%d: no SharedMemory variant", file, line)
		}
		if site.reason != nil {
			return compiledSite{}, fmt.Errorf("schedtest: %s:%d: SharedMemory: %w", file, line, site.reason)
		}
	}
	return site, nil
}

func SSAPredicateMisuse(site, reason string) {
	panic(misuse(site + ": " + reason))
}

type SSATime = ssaTime

func SSANow(now int64) SSATime { return ssaNow(now) }

const SSALastClock = lastClock
const SSAMaxText = maxText

// SSAChoiceCount checks the argument before the actor parks. An
// invalid count is API misuse, not a blocked offer or a user panic.
func SSAChoiceCount(n int, site string) int {
	if n < 1 {
		panic(misuse(site + ": invalid choice count"))
	}
	return n
}

// BindSSALanes records the original declaration independently of
// which rows the generated search can actually merge.
func BindSSALanes[S comparable](m *Machine[S], first, count int, transfers func(S, int, func(int, int, int)), pinned func(*S) bool) {
	m.bindSSALanes(first, count, transfers, pinned)
}

func BindSSAEntry[S comparable](m *Machine[S], independent func(int) bool) {
	m.bindSSAEntry(independent)
}

type StudyPanic = modelPanic

func NewStudyPanic(text, typ string) StudyPanic { return modelPanic{Fault(text), typ} }

// Managed frames and ordinary machines leave this nil. Keep the typed
// search and script bindings out of the copies made by every Explore.
type compiledExecution[S comparable] = *executionData[S]

type executionData[S comparable] struct {
	workspace        *searchScratch[S]
	steps            command.Scheduling
	mode             ModelMode
	typed            searchMethods
	explicitExchange bool
	compact          func(Machine[S]) searchMethods
	responses        []Response[S]
	bindings         compiledScript[S]
}

func (e *executionData[S]) scratch() *searchScratch[S] {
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

// BindSSALabels initializes a fixed machine with the active actor names
// for scripts and replay and an empty workspace for repeated searches.
func BindSSALabels[S comparable](m *Machine[S], labels []string) {
	e := m.editExecution()
	e.bindings.labels = labels
	e.workspace = new(searchScratch[S])
}

// BindSSAChoices associates each suspended ChooseNamed with its options.
// Entry, numeric choices and ordinary steps have no option names.
func BindSSAChoices[S comparable](m *Machine[S], options func(S, int) []string) {
	m.editExecution().bindings.options = options
}

func BindSSAPredicate[S comparable](m *Machine[S], name string, holds func(S) bool, cover bool) {
	e := m.editExecution()
	e.bindings.predicates = maps.Clone(e.bindings.predicates)
	m.bindSSAPredicate(name, holds, cover)
}

// Only the ID view interns snapshots across calls. Keep the report
// and the limit on the same state table as manual Resume calls.
func (opts Options) accountSnapshots() bool {
	return opts.Storage != nil || opts.MaxBytes != 0
}

// Typed searches merge equal snapshots. Keep reference searches and
// checkpoints on the ID view throughout the campaign.
func (m *Machine[S]) directSearch(opts Options) searchMethods {
	if m.execution == nil {
		return nil
	}
	// Interchangeable installs the same explicit group on the typed
	// machine. Use that declaration in both copied and compact searches.
	if m.model != nil && opts.frameReductions() && !m.execution.explicitExchange {
		return nil
	}
	if m.execution.reference() || opts.Checkpoint != nil || opts.accountSnapshots() {
		return nil
	}
	direct := m.compiledSource()
	if direct == nil && opts.Compact && m.execution.compact != nil {
		return m.execution.compact(*m)
	}
	return direct
}

// A user can replace any public Machine callback or start from a
// different state. Only reuse the original search or replay while the
// machine is intact.
func (m *Machine[S]) compiledSource() searchMethods {
	if m.execution.specialized() && m.bound == m.built.bound && m.unchanged(m.built, inWalk|searchOnly) {
		// unchanged compares slice headers. An in-place edit to a
		// response must also disable the original typed search.
		if slices.EqualFunc(m.Responses, m.execution.responses, func(a, b Response[S]) bool {
			return a.Name == b.Name && reflect.ValueOf(a.When) == reflect.ValueOf(b.When) && reflect.ValueOf(a.Then) == reflect.ValueOf(b.Then)
		}) {
			return m.execution.typed
		}
	}
	return nil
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
func compiledView[S comparable](src Machine[S], mode ModelMode, steps command.Scheduling) (Machine[ModelState], error) {
	m := newModelMachine(src.Actors)
	m.execution = &executionData[ModelState]{mode: mode, steps: steps}
	src.editExecution().steps = steps
	var mu sync.Mutex
	states := []S{src.Initial}
	var ids map[S]ModelState
	perState := int64(reflect.TypeFor[S]().Size())
	if mode == ModelOptimized {
		ids = map[S]ModelState{src.Initial: 0}
		// Also count the map key and ID, excluding map overhead and spare capacity.
		perState = 2*perState + int64(reflect.TypeFor[ModelState]().Size())
	}
	m.StorageBytes = func() int64 {
		mu.Lock()
		defer mu.Unlock()
		return int64(len(states)) * perState
	}
	load := func(id ModelState) S {
		mu.Lock()
		defer mu.Unlock()
		return states[id]
	}
	save := func(s S) ModelState {
		mu.Lock()
		defer mu.Unlock()
		if id, ok := ids[s]; ok {
			return id
		}
		id := ModelState(len(states))
		if int(id) != len(states) {
			panic(limitation("compiled state ID limit exceeded"))
		}
		if ids != nil {
			ids[s] = id
		}
		states = append(states, s)
		return id
	}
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
		m.bindSSAPredicate(name, func(id ModelState) bool { return test(load(id)) }, false)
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
		check := &laneVerification[ModelState]{actorRange: lanes.actorRange}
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
			edited, ok := current.compiledSource().(Machine[S])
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

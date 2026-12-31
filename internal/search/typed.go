package search

import (
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/search/visited"
)

func RequestsReductions(opts Options) bool {
	return !opts.Compact && (opts.Symmetry || opts.Auto || opts.Reduction != ReductionNone)
}

// BindLanes records the original declaration independently of
// which rows the generated search can actually merge.
func BindLanes[S comparable](m *Machine[S], first, count int, transfers func(S, int, func(int, int, int)), pinned func(*S) bool) {
	g := ActorRange{first, count}
	if l := m.bind.compiledLanes; l != nil {
		// Only ordinary groups can have more than one declaration.
		if transfers != nil || pinned != nil || l.transfers != nil || l.orbit != nil {
			panic("multiple indexed lane groups")
		}
		l.groups = append(l.groups, g)
		return
	}
	l := &laneVerification[S]{groups: []ActorRange{g}, transfers: transfers}
	m.bind.compiledLanes = l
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
		m.bind.Entry = func(Machine[S]) ([]Choice, func(S) bool) { return nil, nil }
		return
	}
	original := *m
	m.bind.Entry = func(current Machine[S]) ([]Choice, func(S) bool) {
		if !Unchanged(&current, &original, InEntry) {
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

// Managed frames and ordinary machines leave this nil. Keep the typed
// search and script bindings out of the copies made by every Explore.
type compiledExecution[S comparable] = *executionData[S]

type executionData[S comparable] struct {
	workspace        *visited.Scratch[S]
	Steps            command.Scheduling
	mode             ModelMode
	Typed            searchMethods
	explicitExchange bool
	compact          func(Machine[S]) searchMethods
	Responses        []Response[S]
	Bindings         compiledScript[S]
}

func (e *executionData[S]) Scratch() *visited.Scratch[S] {
	if e == nil {
		return nil
	}
	return e.workspace
}

func (e *executionData[S]) scheduling() command.Scheduling {
	if e == nil || e.Steps == "" {
		return command.Machine
	}
	return e.Steps
}

func (e *executionData[S]) specialized() bool { return e != nil && e.Typed != nil }

func (e *executionData[S]) reference() bool {
	return e != nil && (e.mode == ModelReference || e.mode == ModelCompare)
}

func (e *executionData[S]) script() *compiledScript[S] {
	if e == nil {
		return nil
	}
	return &e.Bindings
}

// Machines are values. Rebinding one copy must leave existing searches
// and the original machine used for replay unchanged.
func editExecution[S comparable](m *Machine[S]) *executionData[S] {
	var next executionData[S]
	if m.bind.Execution != nil {
		next = *m.bind.Execution
	}
	m.bind.Execution = &next
	return &next
}

// BindLabels initializes a typed machine with the active actor names
// for scripts and replay and an empty workspace for repeated searches.
func BindLabels[S comparable](m *Machine[S], labels []string) {
	e := editExecution(m)
	e.Bindings.labels = labels
	e.workspace = new(visited.Scratch[S])
}

// BindChoices associates each suspended ChooseNamed with its options.
// Entry, numeric choices and ordinary steps have no option names.
func BindChoices[S comparable](m *Machine[S], options func(S, int) []string) {
	editExecution(m).Bindings.options = options
}

func (m *Machine[S]) bindPredicate(name string, holds func(S) bool, cover bool) {
	if b := m.bind.Execution.script(); b != nil {
		if b.Predicates == nil {
			b.Predicates = make(map[string]func(S) bool)
		}
		b.Predicates[name] = holds
	}
	if cover {
		m.bind.Goals = append(m.bind.Goals, Goal[S]{name, holds})
	}
}

func BindPredicate[S comparable](m *Machine[S], name string, holds func(S) bool, cover bool) {
	e := editExecution(m)
	e.Bindings.Predicates = maps.Clone(e.Bindings.Predicates)
	m.bindPredicate(name, holds, cover)
}

// Both Check and a reusable machine need the same state table as manual
// Resume calls for checkpoints, storage reports and memory limits.
func NeedsSnapshotIDs(opts Options) bool {
	return opts.Checkpoint != nil || opts.Storage != nil || opts.MaxBytes != 0
}

// Typed searches merge equal snapshots. Keep reference searches and
// checkpoints on the ID view throughout the campaign.
func (m *Machine[S]) directSearch(opts Options) searchMethods {
	if m.bind.Execution == nil {
		return nil
	}
	// Interchangeable installs the same explicit group on the typed
	// machine. Use that declaration in both copied and compact searches.
	if m.bind.Managed != nil && RequestsReductions(opts) && !m.bind.Execution.explicitExchange {
		return nil
	}
	if m.bind.Execution.reference() || NeedsSnapshotIDs(opts) {
		return nil
	}
	direct := m.unmodifiedTypedMachine()
	if direct == nil && opts.Compact && m.bind.Execution.compact != nil {
		return m.bind.Execution.compact(*m)
	}
	return direct
}

func (m *Machine[S]) unmodifiedTypedMachine() searchMethods {
	if m.bind.Execution.specialized() && m.unmodifiedCompiledMachine() {
		return m.bind.Execution.Typed
	}
	return nil
}

// Search shortcuts and native replay both run the original callbacks.
func (m *Machine[S]) unmodifiedCompiledMachine() bool {
	if m.bind.Built == nil || m.bind.bound != m.bind.Built.bind.bound || !Unchanged(m, m.bind.Built, InWalk|searchOnly) {
		return false
	}
	// Managed replay refuses response conditions. Typed searches can
	// use them, so also check for edits to the backing array.
	return !m.bind.Execution.specialized() || slices.EqualFunc(m.Responses, m.bind.Execution.Responses, func(a, b Response[S]) bool {
		return a.Name == b.Name && reflect.ValueOf(a.When) == reflect.ValueOf(b.When) && reflect.ValueOf(a.Then) == reflect.ValueOf(b.Then)
	})
}

// Both machines must capture the same Offer and Unstarted at the
// declaration. Only mirror a group when the ID view was still intact.
func (m *Machine[S]) bindExchange(source searchMethods, first, count int) {
	if m.bind.Execution.reference() {
		return
	}
	editExecution(m).Typed = source.withExchange(first, count)
	m.bind.Execution.explicitExchange = true
	built := *m
	built.bind.Built = nil
	m.bind.Built = &built
}

// Compile returns a Machine[ModelState]. Keep typed states behind
// stable IDs for manual stepping, edits, checkpoints and accounting.
// ModelReference and ModelCompare keep a fresh copy at every prefix,
// even when two choices produce equal snapshots.
func IndexTypedSnapshots[S comparable](src Machine[S], mode ModelMode) (Machine[ModelState], error) {
	m := NewModelMachine(src.Actors)
	m.bind.Execution = &executionData[ModelState]{mode: mode, Steps: src.scheduling()}
	load, save, storage := snapshotIDs(src.Initial, mode)
	m.StorageBytes = storage
	m.Offer = func(id ModelState, a int) (string, int) { return src.Offer(load(id), a) }
	m.Resume = func(id ModelState, c Choice) ModelState { return save(src.Resume(load(id), c)) }
	m.Site = func(id ModelState, a int) string { return src.Site(load(id), a) }
	m.Unstarted = func(id ModelState, a int) bool { return src.Unstarted(load(id), a) }
	// Keep the registered names even when a caller replaces Offer
	// or starts the search from another snapshot.
	m.bind.Execution.Bindings.labels = src.bind.Execution.Bindings.labels
	if options := src.bind.Execution.Bindings.options; options != nil {
		m.bind.Execution.Bindings.options = func(id ModelState, actor int) []string { return options(load(id), actor) }
	}
	for name, test := range src.bind.Execution.Bindings.Predicates {
		m.bindPredicate(name, func(id ModelState) bool { return test(load(id)) }, false)
	}
	for _, g := range src.bind.Goals {
		m.bind.Goals = append(m.bind.Goals, Goal[ModelState]{g.name, m.bind.Execution.Bindings.Predicates[g.name]})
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
	m.bind.Execution.Responses = slices.Clone(m.Responses)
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
	if lanes := src.bind.compiledLanes; mode == ModelOptimized && lanes != nil {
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
		m.bind.compiledLanes = check
	}
	if mode == ModelCompare {
		if err := bindComparison(&m, src, load); err != nil {
			return Machine[ModelState]{}, err
		}
	}
	m.bind.Execution.Typed = src
	original := m
	m.bind.Built = &original
	if mode == ModelOptimized && src.Mutation != nil {
		// The journal needs the concrete state. Translate only changes
		// that leave its transitions and layout intact. Check the rest
		// with the same guard as the unedited fast path.
		m.bind.Execution.compact = func(current Machine[ModelState]) searchMethods {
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
	if mode == ModelOptimized && src.bind.Entry != nil {
		m.bind.Entry = func(current Machine[ModelState]) ([]Choice, func(ModelState) bool) {
			if !Unchanged(&current, &original, InEntry) {
				return nil, nil
			}
			prefix, stable := src.bind.Entry(src)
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

// BindTyped uses a typed traversal while the managed callbacks are intact.
func BindTyped[S comparable](m *Machine[ModelState], src Machine[S]) {
	m.bind.Execution = &executionData[ModelState]{Typed: src, Responses: slices.Clone(m.Responses)}
	original := *m
	original.bind.Built = nil
	m.bind.Built = &original
}

func BindScheduling[S comparable](m *Machine[S], steps command.Scheduling) {
	editExecution(m).Steps = steps
}

func HasPredicates[S comparable](m *Machine[S]) bool {
	b := m.bind.Execution.script()
	return b != nil && len(b.Predicates) > 0
}

func WorkspaceUsage[S comparable](m *Machine[S]) visited.Retained {
	return m.bind.Execution.Scratch().Retained()
}

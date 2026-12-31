package schedtest

import (
	"cmp"
	"errors"
	"fmt"
	"math/bits"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search/visited"
)

// ErrStorageLimit means the machine exceeded Options.MaxBytes.
var ErrStorageLimit = errors.New("schedtest: snapshot storage limit exceeded")

// Read accounting outside the scenario failure boundary. Replay drops
// search budgets, so it cannot reproduce an accounting panic.
func readStorage(read func() int64) (used int64, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("schedtest: StorageBytes: %v", panicError(v))
		}
	}()
	return read(), nil
}

// Remember why accounting stopped a search. A check in the code under
// test can independently return ErrStorageLimit.
type storageBudget struct {
	read  func() int64
	limit int64
	full  bool
	err   error
}

func (b *storageBudget) check() error {
	if b == nil || b.limit == 0 {
		return nil
	}
	if b.err == nil {
		used, err := readStorage(b.read)
		b.err = err
		if used > b.limit {
			b.full, b.err = true, ErrStorageLimit
		}
	}
	return b.err
}

// Machine explores schedules by copying Snapshot, which holds the shared state and
// all actor frames. Use only booleans, integers, strings, structs and fixed
// arrays. Offer and Resume must depend only on their arguments.
type Machine[Snapshot comparable] struct {
	Initial Snapshot
	// untested searches skip the symmetry test because the caller
	// compares them with the full search.
	untested bool
	// isolate keeps callbacks off the goroutine of the caller, see isolated.
	isolate bool
	Actors  int
	// Offer returns a label and the number of choices. Zero means the
	// actor cannot run in this state.
	Offer func(Snapshot, int) (string, int)
	// Resume returns the state after one chosen operation.
	Resume func(Snapshot, Choice) Snapshot
	// Check runs after every transition, including visits to known
	// states. The lane walk of a compiled scenario skips the scenario's
	// own Check on known states, which already passed. A Check set by
	// the caller always runs.
	Check func(Snapshot) error
	// CheckTransition checks each step before state merging. Both snapshots
	// are immutable. Like Check, it must be safe to repeat during replay.
	CheckTransition func(before Snapshot, choice Choice, after Snapshot) error
	// Terminal checks for deadlock when no actor can run.
	Terminal func(Snapshot) error
	// Eventually must hold at least once on every maximal path.
	Eventually func(Snapshot) bool
	// Responses are independent recurring progress obligations.
	Responses []Response[Snapshot]
	// Delay offers a positive clock advance after the actor choices.
	Delay func(Snapshot) time.Duration
	// ClockAccess covers the deadline guard and effects of a clock jump.
	// ReductionDPOR requires it on timed machines.
	ClockAccess func(Snapshot) Access
	// Site locates a step in the source for failure reports. Start
	// a location with the filename, or use ./ before a filename
	// following a label, for example "write ./order test.go:42".
	Site func(Snapshot, int) string
	// StorageBytes estimates the retained snapshot payload in bytes.
	StorageBytes func() int64
	// Changes describes a transition for a diagnostic replay of opaque states.
	Changes func(Snapshot, Snapshot) []Change
	// History annotates the final failure replay with synchronization events.
	History func([]Event) []WaitEdge
	// Canonical maps symmetric states to a common key, preserving behavior.
	// A search with Options.Symmetry that passes then walks part of the full
	// graph to test that, which calls Check and the other callbacks again.
	Canonical func(Snapshot) Snapshot
	// Unstarted reports whether the actor is still at its initial entry.
	// Once false it must remain false along that path.
	Unstarted func(Snapshot, int) bool
	// Representative selects one actor per equivalent group. ReductionDPOR
	// uses Canonical for state merging and ignores Representative.
	Representative func(Snapshot, int) bool
	// Access must include everything through the next gate. Independent
	// actions must commute and preserve each other's enabled choices.
	Access   func(Snapshot, int) Access
	Mutation *Mutation[Snapshot] // optional generated in-place transitions

	execution compiledExecution[Snapshot]
	model     *modelExecution
	goals     []goal[Snapshot]
	// reached holds the witnesses of an earlier search with a reduction.
	reached []Witness
	native  replayFunc
	// symmetryReason describes the symmetry found when Canonical is set,
	// or why symmetry is unavailable when Canonical is nil.
	symmetryReason    string
	describesExchange bool // Interchangeable supplied the reason
	exchange          []actorRange
	firstEntry        func(Snapshot, int) bool // only the declared registration order
	compiledLanes     *laneVerification[Snapshot]
	// built is the compiled machine before the caller could change it.
	built *Machine[Snapshot]
	// testSymmetry returns a test of the assumption behind Symmetry for the
	// states of one search. It returns nil if the machine runs the test in
	// Resume or merges nothing.
	testSymmetry func(deadline time.Time) func(Snapshot) error
	bound        *boundObservers[Snapshot]
	seenOnResume func(Snapshot) bool
	stateID      func(Snapshot) uint32
	instance     uint64 // distinguishes machines whose state IDs are local
	walkFactory  func(Machine[Snapshot]) Machine[Snapshot]
	// recordResume returns a Resume that writes each step's accesses to
	// the record, or nil if the caller replaced Resume, Access or Offer in
	// the given machine. Partial order reduction uses it instead of
	// Access for steps the search runs anyway.
	recordResume  func(Machine[Snapshot], *stepRecord) func(Snapshot, Choice) Snapshot
	entry         func(Machine[Snapshot]) ([]Choice, func(Snapshot) bool)
	startTogether func() bool
	startConflict func() bool
	forkWalk      func(Snapshot) Machine[Snapshot]
	leave         func(Snapshot)
	storage       func() (int64, int64, int64)
}

// Search explores m and fails t on the first error. By default it copies
// the state at each branch and skips states that compare equal. Steps
// counts transitions, so a shared prefix counts only once.
func (m Machine[Snapshot]) Search(t testing.TB, opts Options) Stats {
	t.Helper()
	if opts.Auto {
		t.Log("schedtest:", m.Explain(opts))
	}
	stats, err := m.Explore(opts)
	reportRun(t, m.scheduling(), opts, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

// traversal holds the machine, path and visited state for one search worker.
type traversal[S comparable] struct {
	deadline     time.Time
	storage      *storageBudget
	pool         *pool
	idle         chan *traversal[S]
	machine      Machine[S]
	opts         Options
	stats        Stats
	copies       visited.Copies[S]
	progressSeen map[S]int // Tarjan positions in place of copies for a serial progress walk
	ids          visited.IDs
	sleeps       map[S]uint64
	// sleepIDs replaces sleeps, indexed by state ID, with ids marking
	// the states seen.
	sleepIDs []uint64
	// sleepAccess holds, by path depth, the accesses of each sleeping or
	// explored actor when the machine records them from real steps.
	sleepAccess [][64]Access
	step        *stepRecord
	// offers stacks the choices on the current DPOR or response path.
	offers []alternative
	// The sleepers' word sets form a stack.
	reads, writes []int64
	sets          []wordSet
	prefix        []Choice
	path          []Choice
	callback      callbackKind
	counted       bool // reporting a witness from paths already counted and traced
}

// Explore runs the machine without a testing handle. Use errors.As to
// extract a *Failure when a schedule fails. Invalid options can produce
// an error before the search starts.
//
// Stats.States counts distinct states reached by a transition. The
// last actor is part of the key under a preemption bound. A single
// schedule skips the visited table and reports zero states. The
// initial state counts only if a step returns to it, and the search then
// expands it a second time. ReductionDPOR instead counts the states it
// expanded other than the initial state. When a reduction turns out to
// depend on mutable entry state, misses a coverage goal or merges states
// that differ, Explore repeats the search without it. Trace can see both
// attempts. OnCover gets each witness once, after the final search.
func (m Machine[Snapshot]) Explore(opts Options) (stats Stats, result error) {
	if direct := m.directSearch(opts); direct != nil {
		return direct.Explore(opts)
	}
	if err := opts.defaults(m.scheduling()); err != nil {
		return Stats{}, err
	}
	if opts.Auto {
		m.selectMode(&opts)
	}
	// Even a replay or a search limited to one processor must report
	// callback exits if the caller requested workers.
	m.isolate = m.isolate || opts.Workers > 1
	opts, route, err := m.prepareSearch(opts)
	if err != nil {
		return Stats{}, err
	}
	if opts.Workers > 1 {
		opts.Workers = min(opts.Workers, runtime.GOMAXPROCS(0))
	}
	if opts.Iterative {
		// Report the storage of the last pass, which holds the most states.
		report := opts.Storage
		var last *StorageStats
		if report != nil {
			opts.Storage = func(s StorageStats) { last = &s }
		}
		st, err := opts.iterate(m.Explore)
		if last != nil {
			report(*last)
		}
		return st, err
	}
	together := opts.Reduction == ReductionPartialOrder && opts.Symmetry
	deadline := opts.deadline()
	if opts.Verify {
		return m.verify(opts)
	}
	original := m
	if opts.Symmetry {
		if why := m.untestable(); why != "" {
			st, _, err := original.withoutSymmetry(opts, deadline, Stats{}, why)
			return st, err
		}
	}
	asked := opts
	if opts.Symmetry && opts.Reduction != ReductionDPOR && opts.Graph == nil && !opts.Compact && m.walkFactory != nil {
		m = m.walkFactory(m)
	}
	if together {
		opts.Reduction = ReductionNone
		if err := m.prepareTogether(); err != nil {
			return Stats{}, err
		}
	}
	if opts.Symmetry && !original.untested && m.testSymmetry != nil {
		if test := m.testSymmetry(deadline); test != nil {
			// The test keeps what it finds in the initial state for the
			// next call.
			test(m.Initial)
			check := m.Check
			m.Check = func(s Snapshot) error {
				if err := test(s); err != nil || check == nil {
					return err
				}
				return check(s)
			}
		}
	}
	var prefix []Choice
	var changed bool
	if opts.Reduction == ReductionEntry {
		var stable func(Snapshot) bool
		prefix, stable = m.entry(m)
		if stable != nil {
			check := m.Check
			m.Check = func(s Snapshot) error {
				if !stable(s) {
					changed = true
					return errors.New("actor entry depends on mutable state")
				}
				if check == nil {
					return nil
				}
				return check(s)
			}
		}
	}
	storage := storageBudget{read: m.StorageBytes, limit: opts.MaxBytes}
	if opts.MaxBytes != 0 {
		check := m.Check
		m.Check = func(s Snapshot) error {
			if check != nil {
				if err := check(s); err != nil {
					return err
				}
			}
			return storage.check()
		}
	}
	x := traversal[Snapshot]{path: []Choice{}, prefix: prefix, deadline: deadline, machine: m, opts: opts}
	if opts.MaxBytes != 0 {
		x.storage = &storage
	}
	if opts.Reduction == ReductionPartialOrder && m.recordResume != nil && opts.Workers <= 1 && !opts.Symmetry {
		rec := new(stepRecord)
		if resume := m.recordResume(m, rec); resume != nil {
			x.step, x.machine.Resume = rec, resume
		}
	}
	// Only walk, parallel and progress call claim. Replay, DPOR, budgets
	// and compact search keep their own records.
	switch {
	case (opts.Reduction == ReductionPartialOrder || opts.Reduction == ReductionDynamicOrder) && m.stateID != nil && opts.Workers <= 1:
		x.ids = visited.NewIDs()
		x.sleepIDs = []uint64{}
	case opts.Reduction == ReductionPartialOrder || opts.Reduction == ReductionDynamicOrder:
		x.sleeps = make(map[Snapshot]uint64, opts.ExpectedStates)
	case opts.Schedule != "" || opts.Reduction == ReductionDPOR || opts.policy() || opts.Compact || m.seenOnResume != nil:
	case m.stateID != nil && !opts.Exhaustive:
		x.ids = visited.NewIDs()
	case m.Eventually != nil && opts.Workers <= 1:
		x.progressSeen = make(map[Snapshot]int, opts.ExpectedStates)
	default:
		if scratch := m.execution.scratch(); scratch != nil && opts.Workers <= 1 {
			x.copies = scratch.TakeCopies(opts.ExpectedStates)
			defer scratch.PutCopies(&x.copies)
		} else {
			x.copies = visited.NewCopies[Snapshot](opts.ExpectedStates)
		}
	}
	if opts.Graph != nil {
		x.machine = recordGraph(m, opts.Graph)
	}
	// Claim the checkpoint before reading its coverage and hold it until
	// the coverage is written back.
	var cp *Checkpoint
	if opts.policy() && route == nil {
		if cp, err = x.openCheckpoint(); err != nil {
			return Stats{}, err
		}
		defer func() {
			// Accounting can fail before traversal or while reporting its
			// result. Only a genuine byte limit permits a retry.
			if storage.err != nil && !storage.full {
				cp.data.Failed = true
			}
			cp.release()
		}()
	}
	var covered *coverage[Snapshot]
	if len(m.goals) > 0 || opts.Checkpoint != nil && len(opts.Checkpoint.data.Goals) > 0 {
		covered = &coverage[Snapshot]{pending: slices.Clone(m.goals)}
		covered.keep(m.reached)
		if opts.Checkpoint != nil {
			if err := covered.restore(&cp.data); err != nil {
				return Stats{}, err
			}
		}
	}
	// Report storage once the options are accepted. A retry reports its
	// own run, and verify reports through the searches it starts.
	if opts.Storage != nil {
		defer func() {
			if changed || together && m.startConflict() || storage.err != nil && !storage.full {
				return
			}
			var failure error
			exit := original.isolated(func() {
				if m.storage != nil {
					modelExecution, visited, cache := m.storage()
					opts.Storage(StorageStats{modelExecution, visited, cache})
					return
				}
				var used int64
				if used, failure = readStorage(m.StorageBytes); failure == nil {
					opts.Storage(StorageStats{Snapshots: used})
				}
			})
			if exit != nil {
				if f, ok := result.(*Failure); ok { //nolint:errorlint // Explore returns its own failure without wrapping it.
					f.incomplete(exit)
				}
				failure = exit
			}
			if failure != nil && result == nil {
				result, storage.err = failure, failure
				stats.Complete, stats.BoundComplete = false, false
			}
		}()
	}
	if err := storage.check(); err != nil {
		if cp != nil {
			x.stats.States = len(cp.data.Seen)
		}
		return x.stats, err
	}
	if covered != nil && route == nil {
		err = covered.attach(&x.machine, &x.path)
		if err != nil && cp != nil {
			cp.data.Failed = true
		}
	}
	if err != nil {
		// A coverage goal failed in the initial state.
	} else if route != nil {
		x.stats.Replayed = true
		r := x.machine.newReplay(opts)
		err = original.isolatedError(func() error { return sound(r.run(route)) })
		x.path, x.stats.Steps, covered = r.path, len(r.path), r.covered
		if failed := original.isolatedError(x.finishLast); err == nil {
			err = failed
		} else {
			x.callback = noCallback // The replay failed before Trace ran.
		}
	} else if exit := original.isolated(func() {
		switch {
		case opts.Reduction == ReductionDPOR:
			err = x.dpor()
		case cp != nil:
			err = x.budget(cp)
		case opts.Compact:
			err = x.compact()
		case opts.Workers > 1 && opts.MaxRuns <= 0:
			err = x.parallel()
			if err == nil && x.stats.Complete && m.Eventually != nil {
				x.counted = true
				err = x.progress(true)
			}
		case m.Eventually != nil:
			err = x.progress(false)
		default:
			err = x.walk()
		}
		err = sound(err)
	}); exit != nil {
		err = exit
	}
	x.stats.States += x.copies.Count() + len(x.sleeps)
	if err == nil && len(m.Responses) > 0 && x.stats.Complete {
		x.counted = true
		err = original.isolatedError(x.responses)
		if err != nil {
			x.stats.Complete = false
		}
	}
	// The steps of the sample can add to what the search stored.
	full := err == nil && storage.check() != nil
	if err == nil && !full && x.stats.Complete && opts.Symmetry && !original.untested && original.model == nil && route == nil {
		if exit := original.isolated(func() {
			proof := original.symmetryProof(opts.Reduction)
			err = proof.sampleSymmetry(x.stats, deadline, x.storage)
		}); exit != nil {
			err = exit
			x.counted = true // the path of the search is complete
		}
		if err != nil {
			x.path = nil
		}
	}
	if storage.err != nil && !storage.full {
		x.stats.Complete, x.stats.BoundComplete = false, false
		return x.stats, storage.err
	}
	// A reduction can omit an intermediate state observed by a goal.
	// Positive witnesses use actual transitions, so keep them. Before
	// rejecting a goal, retry without ordering constraints within what is
	// left of the budgets. A full storage ends the search below.
	skipped := false
	if err == nil && !full && covered != nil && len(covered.pending) > 0 && route == nil &&
		opts.Reduction != ReductionNone && x.stats.Complete {
		again := opts
		again.Reduction, again.Auto = ReductionNone, false
		if again.spend(deadline, x.stats) {
			changed = true
			original.reached = covered.hits
			return original.retry(again, x.stats)
		}
		skipped, x.stats.Complete = true, false
	}
	if changed {
		opts.Reduction, opts.Auto = ReductionNone, false
		return original.retry(opts, x.stats)
	}
	// Even after sound, inspecting an error can call a user method
	// that exits its goroutine. Keep classification with the callbacks.
	var wrong *asymmetry
	var plan, exited, limited bool
	if err != nil {
		if exit := original.isolated(func() {
			if opts.Symmetry {
				wrong, _ = find[*asymmetry](err)
			}
			if wrong != nil {
				return
			}
			plan = planIssue(err)
			if plan {
				return
			}
			if p, ok := find[*panicFailure](err); ok {
				if x.callback != noCallback {
					p.callback = x.callback
				}
				exited = p.exited
			}
			limited = has[pathLimit](err)
		}); exit != nil {
			err, exited = exit, true
		}
	}
	if wrong != nil {
		why := wrong.what
		if wrong.cut {
			// No limit is left for another search.
			x.stats.Complete, x.stats.BoundComplete = false, false
			x.stats.SymmetryDropped = why
			return x.stats, nil
		}
		if len(x.path) > 0 {
			why = fmt.Sprintf("%s, after steps %v", why, x.path)
		}
		if p := original.model; p != nil {
			p.mu.Lock()
			p.asymmetric = why
			p.mu.Unlock()
		}
		var st Stats
		st, changed, err = original.withoutSymmetry(asked, deadline, x.stats, why)
		return st, err
	}
	if together && m.startConflict() {
		// Discard the speculative walk and its visited keys. The ordinary
		// symmetry search explores every ordering of actor registration.
		return original.retry(opts, x.stats)
	}
	// Save the witnesses before any return. A resumed search does not
	// revisit the states that reached them.
	if covered != nil && opts.Checkpoint != nil {
		cp.data.Covered = covered.hits
	}
	if cp != nil {
		cp.data.OverBudget = full
	}
	if storage.full {
		x.stats.Complete = false
		x.stats.BoundComplete = false
		return x.stats, ErrStorageLimit
	}
	if plan {
		return x.stats, err
	}
	if err != nil {
		// A merge can reach Trace before the search polls every actor
		// and the clock. Give a failure on the path precedence over Trace.
		trace := x.callback == traceCallback
		// Calling an exiting callback again would end the caller's goroutine.
		if exited {
			x.stats.Complete, x.stats.BoundComplete = false, false
		}
		// An exit from here on must not hide err.
		var exit error
		if route == nil && (x.callback == noCallback || trace) {
			// Workers check safety before Eventually, a response search
			// does not repeat a condition in a merged state, and a goal is
			// not asked again once it holds. At the step limit, a plain
			// search does not ask the actors after the first ready one.
			// The path shows none of this, so report what its replay
			// finds first.
			if !exited && (trace || limited || opts.Workers > 1 && m.Eventually != nil || len(m.Responses) > 0 || len(m.goals) > 0) {
				r := original.newReplay(opts)
				exit = original.isolated(func() {
					first := r.run(x.path)
					// A path of a wrong Mutation may not replay at all.
					if modelFailure(first) || has[*panicFailure](first) || has[pathLimit](first) {
						err, x.path = first, r.path
					}
				})
			}
			if !trace && !x.counted {
				exit = cmp.Or(exit, original.isolated(func() { x.finishLast() })) // err came first
			}
		}
		if x.path == nil {
			x.path = []Choice{}
		}
		f := &Failure{Run: x.stats.Runs, Cause: err, Path: x.path, requested: route,
			stutter: opts.Stutter, weakFair: opts.WeakFair, customFair: len(opts.FairActions) > 0}
		if len(route) > opts.MaxSteps {
			f.requestLimit = opts.MaxSteps
		}
		if opts.Graph != nil {
			opts.Graph.highlight(x.path)
			g := *opts.Graph
			f.Graph = &g
		}
		if !exited {
			exit = cmp.Or(original.isolated(func() { original.diagnose(f, opts, route == nil || minimizing()) }), exit)
			if exit != nil {
				f.incomplete(exit)
			}
		}
		return x.stats, f
	}
	if covered != nil {
		if opts.Checkpoint != nil && !cp.data.Completed {
			return x.stats, nil
		}
		if cp != nil {
			cp.data.Failed = true
		}
		// Minimizing witnesses resumes the machine and can allocate
		// snapshots after the traversal has finished.
		overBudget := func() bool {
			return storage.check() != nil
		}
		if route != nil {
			route = x.path // include the labels resolved by replay
		}
		err = original.isolatedError(func() error { return covered.report(m, opts, route, overBudget) })
		if storage.err != nil {
			if cp != nil {
				cp.data.Failed, cp.data.OverBudget = !storage.full, storage.full
			}
			x.stats.Complete, x.stats.BoundComplete = false, false
			return x.stats, storage.err
		}
		if cp != nil {
			cp.data.Failed = err != nil
		}
		if err != nil {
			if skipped {
				err = fmt.Errorf("%w; the reduction can skip states, and the budget is spent, so raise it or search without the reduction", err)
			}
			if !x.stats.Complete {
				err = incompleteCoverage{err}
			}
			x.stats.Complete = false
			x.stats.BoundComplete = false
		}
		return x.stats, err
	}
	return x.stats, nil
}

// validate rejects option combinations that Explore cannot run on m.
func (m *Machine[Snapshot]) validate(opts Options) error {
	_, err := m.previewMode(opts)
	return err
}

// previewMode prepares the same options as Explore without starting a search.
func (m *Machine[Snapshot]) previewMode(opts Options) (Options, error) {
	opts, _, err := m.prepareSearch(opts)
	if err == nil && opts.Symmetry && opts.Reduction == ReductionPartialOrder && m.untestable() == "" {
		// The combined search prepares a fresh lane walk. A caller
		// can replace a callback and make the walk unavailable.
		err = m.walkFactory(*m).prepareTogether()
	}
	return opts, err
}

func (m Machine[Snapshot]) prepareTogether() error {
	if m.startTogether == nil || !m.startTogether() {
		return fmt.Errorf("schedtest: partial order with symmetry requires cacheable lane steps")
	}
	return nil
}

// prepareSearch checks the caller's options before dropping settings
// ignored by replay. Return the same options we checked for this mode.
func (m *Machine[Snapshot]) prepareSearch(opts Options) (Options, []Choice, error) {
	if err := opts.validate(); err != nil {
		return opts, nil, err
	}
	if err := opts.Checkpoint.validateID(); err != nil {
		return opts, nil, err
	}
	if name := opts.without(onValue); name != "" {
		return opts, nil, fmt.Errorf("schedtest: %s requires the native runner", name)
	}
	if opts.OnCover != nil && len(m.goals) == 0 {
		return opts, nil, fmt.Errorf("schedtest: OnCover requires a Cover goal")
	}
	if opts.Storage != nil && m.StorageBytes == nil {
		return opts, nil, fmt.Errorf("schedtest: Storage requires snapshot storage accounting")
	}
	opts = opts.forSchedule()
	route, err := parseSchedule(opts.Schedule)
	if err != nil {
		return opts, nil, err
	}
	return opts, route, m.validateMode(opts)
}

func (m *Machine[Snapshot]) validateMode(opts Options) error {
	if opts.Verify && (opts.MaxRuns > 0 || opts.Exhaustive || opts.Workers > 1) {
		return fmt.Errorf("schedtest: verification requires an unlimited serial value search")
	}
	if opts.Verify && (m.model != nil && m.model.reference || m.execution.reference()) {
		return fmt.Errorf("schedtest: verification compares merged states, which ModelReference and ModelCompare never have")
	}
	for i, r := range m.Responses {
		if r.Name == "" || r.When == nil || r.Then == nil {
			return fmt.Errorf("schedtest: invalid response %d", i)
		}
		for _, prev := range m.Responses[:i] {
			if prev.Name == r.Name {
				return fmt.Errorf("schedtest: duplicate response %q", r.Name)
			}
		}
	}
	if opts.Stutter && !m.hasProgress() {
		return fmt.Errorf("schedtest: stuttering requires a progress condition")
	}
	if m.hasProgress() {
		if name := opts.without(withProgress); name != "" {
			return fmt.Errorf("schedtest: progress requires the full value graph, without %s", name)
		}
	}

	if opts.Graph != nil && (opts.Iterative || opts.Verify || opts.Checkpoint != nil) {
		return fmt.Errorf("schedtest: graph recording requires a single traversal")
	}
	if len(m.goals) > 0 && (opts.Iterative || opts.Compact || opts.Symmetry || opts.Workers > 1) {
		return fmt.Errorf("schedtest: Cover requires a serial search without iterative bounds, compaction or symmetry")
	}
	if m.Actors < 0 || m.Offer == nil || m.Resume == nil {
		return fmt.Errorf("schedtest: invalid machine")
	}
	if err := checkValue(reflect.TypeFor[Snapshot]()); err != nil {
		return err
	}
	if m.CheckTransition != nil && (opts.Reduction != ReductionNone || opts.Compact || opts.Symmetry) {
		return fmt.Errorf("schedtest: transition checks require unreduced copied states")
	}
	if opts.Reduction != ReductionNone && (opts.Exhaustive || opts.Compact || opts.policy()) {
		return fmt.Errorf("schedtest: order reduction requires a safety search with state merging and no compact storage or ordering policy")
	}
	switch opts.Reduction {
	case ReductionNone:
	case ReductionPartialOrder:
		if opts.Symmetry {
			if opts.Workers > 1 || opts.Verify || opts.Trace != nil || opts.Graph != nil || opts.budgeted() || opts.MaxRuns != 0 || m.walkFactory == nil {
				return fmt.Errorf("schedtest: partial order with symmetry requires an unlimited serial lane search")
			}
		} else if m.Access == nil || m.Actors > 64 {
			return fmt.Errorf("schedtest: partial order requires at most 64 actors and access information")
		}
	case ReductionDynamicOrder:
		if m.Actors > 64 || opts.Symmetry {
			return fmt.Errorf("schedtest: dynamic order requires at most 64 actors and no symmetry")
		}
	case ReductionEntry:
		if m.entry == nil || opts.Workers > 1 || opts.MaxRuns > 0 || opts.budgeted() || opts.Trace != nil || opts.Graph != nil || opts.Symmetry {
			return fmt.Errorf("schedtest: entry reduction requires entry information and an unlimited serial safety search without tracing or symmetry")
		}
	case ReductionDPOR:
		if m.Access == nil || m.Actors > 64 || m.Delay != nil && (m.ClockAccess == nil || m.Actors == 64) || opts.Workers > 1 {
			return fmt.Errorf("schedtest: DPOR requires serial exploration, access sets for all choices and at most 64 actors including the clock")
		}
	}
	if opts.Symmetry && (m.Canonical == nil || opts.Exhaustive) {
		if m.Canonical == nil && m.symmetryReason != "" {
			return fmt.Errorf("schedtest: symmetry unavailable: %s", m.symmetryReason)
		}
		return fmt.Errorf("schedtest: symmetry requires a canonical key and state merging")
	}
	if p := m.Mutation; opts.Compact && (opts.Workers > 1 || opts.Exhaustive || p == nil || p.Bind == nil || p.Offer == nil || p.Access == nil || p.Apply == nil && p.ApplyTracked == nil) {
		return fmt.Errorf("schedtest: compact search requires a serial mutation plan with state merging")
	}
	if opts.Audit && !opts.Compact {
		return fmt.Errorf("schedtest: value audit requires compact mode")
	}
	if opts.Rescan && !opts.Compact {
		return fmt.Errorf("schedtest: array rescan requires compact mode")
	}
	if err := m.validateFairness(opts); err != nil {
		return err
	}
	if opts.policy() && (opts.Compact || opts.Symmetry) || opts.budgeted() && (opts.Verify || opts.Workers > 1) {
		return fmt.Errorf("schedtest: budgeted value search requires serial safety exploration without reductions")
	}
	if opts.MaxBytes != 0 && (m.StorageBytes == nil || opts.Compact || opts.Verify || opts.Workers > 1) {
		return fmt.Errorf("schedtest: MaxBytes requires a serial safety machine with storage accounting")
	}
	if opts.Graph != nil && (opts.Workers > 1 || opts.Compact || opts.Reduction == ReductionPartialOrder || opts.Reduction == ReductionDynamicOrder) {
		return fmt.Errorf("schedtest: graph recording requires a serial safety search without speculative steps")
	}
	return nil
}

// retry discards the speculative state graph but counts all the work
// already done. The caller has deducted it from any remaining budget.
func (m Machine[Snapshot]) retry(o Options, done Stats) (Stats, error) {
	st, err := m.Explore(o)
	offsetFailure(err, done.Runs)
	st.Runs += done.Runs
	st.Steps += done.Steps
	return st, err
}

// walk starts depth-first exploration at the initial state and preserves the
// path on panic.
func (x *traversal[S]) walk() (err error) {
	defer catchPanic(&err)
	state := x.machine.Initial
	for _, c := range x.prefix {
		if ok, err := x.beginStep(c); !ok {
			return err
		}
		next := x.machine.Resume(state, c)
		if err := x.machine.checkStep(state, c, next); err != nil {
			return err
		}
		x.claim(next, 0)
		state = next
	}
	x.stats.Complete, err = x.visit(state, 0, 0)
	return err
}

// Check before polling the next actor or clock as well as before
// taking a step. An offer can itself fail and finish another path.
func (x *traversal[S]) outOfRuns() bool {
	return x.opts.MaxRuns > 0 && x.stats.Runs >= x.opts.MaxRuns
}

func (x *traversal[S]) exhausted() bool { return x.outOfRuns() || past(x.deadline) }

// beginStep records the next choice unless a budget stops the search.
// Exceeding the depth limit is an error.
func (x *traversal[S]) beginStep(c Choice) (bool, error) {
	if x.exhausted() {
		return false, nil
	}
	if len(x.path) >= x.opts.MaxSteps {
		return false, pathLimit(x.opts.MaxSteps)
	}
	x.path = append(x.path, c)
	x.stats.Steps++
	return true, nil
}

// finish counts a completed path and gives the trace callback its own copy.
func (x *traversal[S]) finish() {
	x.stats.Runs++
	if x.opts.Trace != nil {
		x.callback = traceCallback
		x.opts.Trace(slices.Clone(x.path))
		x.callback = noCallback
	}
}

// finishLast calls finish where no search is left to recover from a panic of
// the trace callback.
func (x *traversal[S]) finishLast() (err error) {
	defer catchPanic(&err)
	x.finish()
	return nil
}

// visit explores each enabled variant and leaves the path intact on failure. A
// false result without an error means the search stopped early.
//
// done holds actors an earlier visit of the state already explored. They
// are skipped but, unlike sleepers, do not pass on to children.
func (x *traversal[S]) visit(state S, sleep, done uint64) (bool, error) {
	depth := len(x.path)
	reads, writes, sets := len(x.reads), len(x.writes), len(x.sets)
	leaf := true
	// This loop lists the offers like expand, which it repeats rather than
	// calls, because a call per offer costs up to 17 percent of a plain
	// search. The random tests in differential_test.go replay the paths
	// that searches report, which catches the two drifting apart.
	for actor := 0; actor <= x.machine.Actors; actor++ {
		if actor == x.machine.Actors && x.machine.Delay == nil {
			break
		}
		if x.outOfRuns() {
			return false, nil
		}
		var c Choice
		var count int
		if actor == x.machine.Actors {
			d := x.machine.Delay(state)
			if d <= 0 {
				break
			}
			c = Choice{Actor: -1, Delay: d}
			count = 1
		} else {
			c.Actor = actor
			if c.Label, count = x.machine.Offer(state, actor); count < 0 {
				negativeCount(actor)
			}
		}
		if count == 0 {
			continue
		}
		// An enabled actor makes this state an inner node even when
		// symmetry leaves its moves to a representative.
		leaf = false
		if c.Actor >= 0 && x.opts.Symmetry && x.machine.Representative != nil {
			x.callback = reductionCallback
			keep := x.machine.Representative(state, actor)
			x.callback = noCallback
			if !keep {
				continue
			}
		}
		if (sleep|done)&(1<<actor) != 0 {
			continue
		}
		// With 64 actors the sets have no bit for the clock. It never
		// sleeps, so an earlier visit has explored it.
		if c.Actor < 0 && done != 0 {
			continue
		}
		var independent, probe uint64
		earlier := sleep
		var union Access
		readStart, writeStart := len(x.reads), len(x.writes)
		exact := false
		if x.step != nil {
			for len(x.sleepAccess) <= depth+1 {
				x.sleepAccess = append(x.sleepAccess, [64]Access{})
			}
		} else if x.opts.Reduction == ReductionPartialOrder && c.Actor >= 0 {
			x.callback = reductionCallback
			independent, probe = sleepSet(state, actor, sleep, x.machine.Access)
			x.callback = noCallback
		} else if x.opts.Reduction == ReductionDynamicOrder {
			probe = sleep
		}
		if x.sleeps != nil || x.sleepIDs != nil {
			sleep |= 1 << actor
		}
		for v := range count {
			if x.pool != nil && x.pool.stopped.Load() {
				return false, nil
			}
			c.Variant = v
			if ok, err := x.beginStep(c); !ok {
				return false, err
			}
			next := x.machine.Resume(state, c)
			if err := x.machine.checkStep(state, c, next); err != nil {
				return false, err
			}
			// A clock advance can enable several callbacks. Explore it
			// after every prefix and wake all sleeping alternatives.
			child := independent
			if x.step != nil {
				a := x.step.access
				union.Read |= a.Read
				union.Write |= a.Write
				union.Probe = union.Probe || a.Probe
				union.Unknown = union.Unknown || a.Unknown
				if a.exact != nil {
					exact = true
					x.reads = append(x.reads, a.exact.reads...)
					x.writes = append(x.writes, a.exact.writes...)
				}
				child, probe = x.stepSleep(depth, c.Actor, earlier, a, x.step.moved)
			}
			if probe != 0 {
				kept, ok := x.dynamicSleep(state, next, c, probe)
				if !ok {
					return false, nil
				}
				child |= kept
			}
			key := next
			if x.opts.Symmetry && x.machine.seenOnResume == nil {
				x.callback = reductionCallback
				key = x.machine.Canonical(next)
				x.callback = noCallback
			}
			pending, done, known := x.claim(key, child)
			if x.step != nil && !known {
				for e := pending; e != 0; e &= e - 1 {
					i := bits.TrailingZeros64(e)
					// Commuting in this state need not preserve the
					// sleeper's accesses. Probe it again in the child.
					if probe&(1<<i) != 0 {
						x.sleepAccess[depth+1][i] = Access{Probe: true}
					} else {
						x.sleepAccess[depth+1][i] = x.sleepAccess[depth][i]
					}
				}
			}
			if known {
				x.finish()
			} else if x.pool == nil || !x.fork(&next, pending, done) {
				if complete, err := x.visit(next, pending, done); !complete || err != nil {
					return false, err
				}
			}
			if !known && x.machine.leave != nil {
				x.machine.leave(next)
			}
			x.path = x.path[:len(x.path)-1]
		}
		// The clock runs last, so nothing follows that could sleep on it.
		if x.step != nil && c.Actor >= 0 {
			if exact {
				union.exact = x.keepWords(readStart, writeStart, count)
			}
			x.sleepAccess[depth][actor] = union
		}
	}
	x.reads, x.writes, x.sets = x.reads[:reads], x.writes[:writes], x.sets[:sets]
	if leaf {
		if x.machine.Terminal != nil {
			if err := x.machine.Terminal(state); err != nil {
				return false, err
			}
		}
		x.finish()
	}
	return true, nil
}

// checkValue rejects snapshot fields that could share mutable data between
// branches.
func checkValue(t reflect.Type) error {
	path, bad := unsupportedField(t)
	switch {
	case bad == nil:
		return nil
	case path == "":
		return fmt.Errorf("schedtest: unsupported snapshot type %s", bad)
	}
	return fmt.Errorf("schedtest: unsupported snapshot type %s in field %s", bad, path)
}

// unsupportedField returns the first type in t that checkValue rejects and
// its field path.
func unsupportedField(t reflect.Type) (string, reflect.Type) {
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "", nil
	case reflect.Array:
		if path, bad := unsupportedField(t.Elem()); bad != nil {
			return joinField("[]", path), bad
		}
		return "", nil
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if path, bad := unsupportedField(f.Type); bad != nil {
				return joinField(f.Name, path), bad
			}
		}
		return "", nil
	}
	return "", t
}

// joinField appends a nested field path, as in Rows[].Pointer.
func joinField(parent, path string) string {
	if path != "" && path[0] != '[' {
		return parent + "." + path
	}
	return parent + path
}

// claim records a visited key and returns the remaining sleep set, the
// actors already explored here, and whether to prune the entire path.
// A machine with seenOnResume decides pruning itself because its
// snapshots name path positions, not states.
func (x *traversal[S]) claim(key S, child uint64) (pending, done uint64, known bool) {
	if seen := x.machine.seenOnResume; seen != nil {
		known := seen(key)
		if !known {
			x.stats.States++
		}
		return child, 0, known
	}
	if x.sleepIDs != nil {
		id := x.machine.stateID(key)
		if int(id) >= len(x.sleepIDs) {
			x.sleepIDs = append(x.sleepIDs, make([]uint64, int(id)+1-len(x.sleepIDs))...)
		}
		if x.ids.Mark(id, nil) {
			return revisit(&x.sleepIDs[id], child)
		}
		x.stats.States++
		x.sleepIDs[id] = child
		return child, 0, false
	}
	if x.ids.Enabled() {
		known := x.ids.Mark(x.machine.stateID(key), x.pool.visitLock())
		if !known {
			x.stats.States++
		}
		return 0, 0, known
	}
	if x.pool != nil {
		x.pool.visited.Lock()
		defer x.pool.visited.Unlock()
	}
	if x.sleeps != nil {
		if prior, seen := x.sleeps[key]; seen {
			child, done, known = revisit(&prior, child)
			if known {
				return child, 0, true
			}
		}
		x.sleeps[key] = child
		return child, done, false
	}
	if x.progressSeen != nil {
		pos, known := x.progressSeen[key]
		switch {
		case !known:
			x.progressSeen[key] = safetyOnly
		case pos == unclaimedRoot:
			x.progressSeen[key] = 0
		default:
			return 0, 0, true
		}
		x.stats.States++
		return 0, 0, false
	}
	return 0, 0, x.copies.Known(&key) && !x.opts.Exhaustive
}

// revisit handles a state seen before with sleep set *prior. An earlier
// visit may have skipped an actor that can now run. Skip only actors
// that slept on both visits, and explore only those that slept on the
// earlier one (Godefroid's sleep sets with state caching).
func revisit(prior *uint64, child uint64) (pending, done uint64, known bool) {
	child &= *prior
	if child == *prior {
		return child, 0, true
	}
	done = ^*prior
	*prior = child
	return child, done, false
}

// checkStep reports a failed operation before inspecting its result.
func (m *Machine[S]) checkStep(before S, choice Choice, after S) error {
	if m.Check != nil {
		if err := m.Check(after); err != nil {
			return err
		}
	}
	if m.CheckTransition != nil {
		return m.CheckTransition(before, choice, after)
	}
	return nil
}

// validateFairness checks the fairness options against the machine. Call
// Options.validate first, which rejects a nil action.
func (m Machine[S]) validateFairness(opts Options) error {
	if (opts.WeakFair || len(opts.FairActions) > 0) && !m.hasProgress() {
		return fmt.Errorf("schedtest: weak fairness requires Eventually or Responses")
	}
	return nil
}

// negativeCount reports the misuse of an Offer that returned a negative
// variant count for actor. Callers compare the count themselves, so the
// search pays for a call only on the failing path.
func negativeCount(actor int) {
	panic(misuse(fmt.Sprintf("schedtest: negative variant count for actor %d", actor)))
}

// pathLimit reports a path that needs more than MaxSteps steps.
type pathLimit int

func (n pathLimit) Error() string { return fmt.Sprintf("path longer than %d steps", int(n)) }

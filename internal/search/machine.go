package search

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"testing"
	"time"
)

// Machine explores schedules by copying Snapshot, which holds the shared state and
// all actor frames. Use only booleans, integers, strings, structs and fixed
// arrays. Offer and Resume must depend only on their arguments.
type Machine[Snapshot comparable] struct {
	Initial Snapshot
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

	bind Bindings[Snapshot]
}

// Bind returns the compiler and search metadata for this machine copy.
// A value copy must not share subsequent changes to its bindings.
func Bind[S comparable](m *Machine[S]) *Bindings[S] { return &m.bind }

// Settings preserves observer and exchange declarations across value
// copies of a handwritten machine. Compiler state stays in the engine.
type Settings[Snapshot comparable] struct {
	// symmetryReason describes the symmetry found when Canonical is set,
	// or why symmetry is unavailable when Canonical is nil.
	SymmetryReason    string
	describesExchange bool // Interchangeable supplied the reason
	Exchange          []ActorRange
	firstEntry        func(Snapshot, int) bool // only the declared registration order
	bound             *boundObservers[Snapshot]
}

func SettingsOf[S comparable](m *Machine[S]) Settings[S]       { return m.bind.Settings }
func ApplySettings[S comparable](m *Machine[S], s Settings[S]) { m.bind.Settings = s }

type Bindings[Snapshot comparable] struct {
	// untested searches skip the symmetry test because the caller
	// compares them with the full search.
	Untested bool
	// isolate keeps callbacks off the goroutine of the caller, see isolated.
	isolate   bool
	Execution compiledExecution[Snapshot]
	Managed   Managed
	Goals     []Goal[Snapshot]
	// reached holds the witnesses of an earlier search with a reduction.
	reached       []Witness
	Native        ReplayFunc
	compiledLanes *laneVerification[Snapshot]
	// built is the compiled machine before the caller could change it.
	Built *Machine[Snapshot]
	// testSymmetry returns a test of the assumption behind Symmetry for the
	// states of one search. It returns nil if the machine runs the test in
	// Resume or merges nothing.
	TestSymmetry func(deadline time.Time) func(Snapshot) error
	Settings[Snapshot]
	SeenOnResume func(Snapshot) bool
	StateID      func(Snapshot) uint32
	instance     uint64 // distinguishes machines whose state IDs are local
	WalkFactory  func(Machine[Snapshot]) Machine[Snapshot]
	// recordResume returns a Resume that writes each step's accesses to
	// the record, or nil if the caller replaced Resume, Access or Offer in
	// the given machine. Partial order reduction uses it instead of
	// Access for steps the search runs anyway.
	RecordResume  func(Machine[Snapshot], *StepRecord) func(Snapshot, Choice) Snapshot
	Entry         func(Machine[Snapshot]) ([]Choice, func(Snapshot) bool)
	StartTogether func() bool
	StartConflict func() bool
	ForkWalk      func(Snapshot) Machine[Snapshot]
	Leave         func(Snapshot)
	Storage       func() (int64, int64, int64)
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
	ReportRun(t, m.scheduling(), opts, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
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
	m.bind.isolate = m.bind.isolate || opts.Workers > 1
	opts, route, err := m.prepareSearch(opts)
	if err != nil {
		return Stats{}, err
	}
	if opts.Workers > 1 {
		opts.Workers = min(opts.Workers, runtime.GOMAXPROCS(0))
	}
	if opts.Iterative {
		return m.iterative(opts)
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
	if opts.Symmetry && opts.Reduction != ReductionDPOR && opts.Graph == nil && !opts.Compact && m.bind.WalkFactory != nil {
		m = m.bind.WalkFactory(m)
	}
	if together {
		opts.Reduction = ReductionNone
		if err := m.prepareTogether(); err != nil {
			return Stats{}, err
		}
	}
	if opts.Symmetry && !original.bind.Untested && m.bind.TestSymmetry != nil {
		m.guardSymmetry(deadline)
	}
	var prefix []Choice
	var changed bool
	if opts.Reduction == ReductionEntry {
		prefix = m.guardEntry(&changed)
	}

	storage := storageBudget{read: m.StorageBytes, limit: opts.MaxBytes}
	if opts.MaxBytes != 0 {
		m.limitStorage(&storage)
	}
	x := traversal[Snapshot]{path: []Choice{}, prefix: prefix, deadline: deadline, machine: m, opts: opts}
	if opts.MaxBytes != 0 {
		x.storage = &storage
	}
	if opts.Reduction == ReductionPartialOrder && m.bind.RecordResume != nil && opts.Workers <= 1 && !opts.Symmetry {
		rec := new(StepRecord)
		if resume := m.bind.RecordResume(m, rec); resume != nil {
			x.step, x.machine.Resume = rec, resume
		}
	}
	if scratch := x.initVisited(); scratch != nil {
		defer scratch.PutCopies(&x.copies)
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
	if len(m.bind.Goals) > 0 || opts.Checkpoint != nil && len(opts.Checkpoint.data.Goals) > 0 {
		covered = &coverage[Snapshot]{pending: slices.Clone(m.bind.Goals)}
		covered.keep(m.bind.reached)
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
			if changed || together && m.bind.StartConflict() || storage.err != nil && !storage.full {
				return
			}
			var failure error
			exit := original.isolated(func() {
				failure = m.reportStorage(opts.Storage)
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

	covered, err = x.execute(&original, cp, covered, route)
	// The steps of the sample can add to what the search stored.
	full := err == nil && storage.check() != nil
	if err == nil && !full && x.stats.Complete && opts.Symmetry && !original.bind.Untested && original.bind.Managed == nil && route == nil {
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
			original.bind.reached = covered.hits
			return original.retry(again, x.stats)
		}
		skipped, x.stats.Complete = true, false
	}
	if changed {
		opts.Reduction, opts.Auto = ReductionNone, false
		return original.retry(opts, x.stats)
	}

	issue := original.classify(err, opts.Symmetry, x.callback)
	if wrong := issue.asymmetry; wrong != nil {
		why := wrong.What
		if wrong.Cut {
			// No limit is left for another search.
			x.stats.Complete, x.stats.BoundComplete = false, false
			x.stats.SymmetryDropped = why
			return x.stats, nil
		}
		if len(x.path) > 0 {
			why = fmt.Sprintf("%s, after steps %v", why, x.path)
		}
		if p := original.bind.Managed; p != nil {
			p.RecordAsymmetry(why)
		}
		var st Stats
		st, changed, err = original.withoutSymmetry(asked, deadline, x.stats, why)
		return st, err
	}
	if together && m.bind.StartConflict() {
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
	if issue.planError {
		return x.stats, issue.cause
	}
	if issue.cause != nil {
		return x.failure(&original, opts, route, issue)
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
				err = IncompleteCoverage{err}
			}
			x.stats.Complete = false
			x.stats.BoundComplete = false
		}
		return x.stats, err
	}
	return x.stats, nil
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

// guardSymmetry checks the assumption behind state merging before the
// caller's own Check. A counterexample makes Explore retry the search.
func (m *Machine[S]) guardSymmetry(deadline time.Time) {
	if test := m.bind.TestSymmetry(deadline); test != nil {
		// The test keeps what it finds in the initial state for the
		// next call.
		test(m.Initial)
		check := m.Check
		m.Check = func(s S) error {
			if err := test(s); err != nil || check == nil {
				return err
			}
			return check(s)
		}
	}
}

// guardEntry watches for changes to the entry choices that we ran as
// a fixed prefix. If they change, Explore retries without the prefix.
func (m *Machine[S]) guardEntry(changed *bool) []Choice {
	prefix, stable := m.bind.Entry(*m)
	if stable != nil {
		check := m.Check
		m.Check = func(s S) error {
			if !stable(s) {
				*changed = true
				return errors.New("actor entry depends on mutable state")
			}
			if check == nil {
				return nil
			}
			return check(s)
		}
	}
	return prefix
}

// searchMethods lets a Machine[ModelState] delegate to a compiled
// machine whose snapshot type only exists in the generated test binary.
type searchMethods interface {
	withExchange(first, count int) searchMethods
	Explore(Options) (Stats, error)
	Explain(Options) string
	replayHistory() func([]Event) []WaitEdge
}

func (m Machine[S]) withExchange(first, count int) searchMethods {
	return m.Interchangeable(first, count)
}

// Storage accounting and checkpoints run on state IDs. Reuse typed
// history only while the original callbacks and initial state match.
func (m Machine[S]) replayHistory() func([]Event) []WaitEdge {
	if m.History == nil {
		if direct := m.unmodifiedTypedMachine(); direct != nil {
			return direct.replayHistory()
		}
	}
	return m.History
}

func ReplayHistory[S comparable](m Machine[S]) func([]Event) []WaitEdge {
	return m.replayHistory()
}

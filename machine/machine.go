// Package machine explores schedules of handwritten state machines.
//
// Put the entire state in a comparable value. Supply Offer to list the
// choices for an actor and Resume to return the next state for one choice.
// Call Machine.Search to fail a test on the first error, or Machine.Explore
// to inspect the result.
package machine

import (
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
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
	// states.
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
	Mutation *Mutation[Snapshot] // optional in-place transitions

	settings search.Settings[Snapshot]
}

func (m Machine[S]) engine() search.Machine[S] {
	e := search.Machine[S]{
		Initial:         m.Initial,
		Actors:          m.Actors,
		Offer:           m.Offer,
		Resume:          m.Resume,
		Check:           m.Check,
		CheckTransition: m.CheckTransition,
		Terminal:        m.Terminal,
		Eventually:      m.Eventually,
		Responses:       m.Responses,
		Delay:           m.Delay,
		ClockAccess:     m.ClockAccess,
		Site:            m.Site,
		StorageBytes:    m.StorageBytes,
		Changes:         m.Changes,
		History:         m.History,
		Canonical:       m.Canonical,
		Unstarted:       m.Unstarted,
		Representative:  m.Representative,
		Access:          m.Access,
		Mutation:        m.Mutation,
	}
	search.ApplySettings(&e, m.settings)
	return e
}

// Search explores m and fails t on the first error. By default it copies
// the state at each branch and skips states that compare equal. Steps
// counts transitions, so a shared prefix counts only once.
func (m Machine[S]) Search(t testing.TB, opts Options) Stats {
	t.Helper()
	return m.engine().Search(t, opts)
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
func (m Machine[S]) Explore(opts Options) (Stats, error) {
	return m.engine().Explore(opts)
}

// Explain describes the search strategy selected for opts.
func (m Machine[S]) Explain(opts Options) string { return m.engine().Explain(opts) }

// Enabled reports whether any choice available in state matches action.
// It includes clock advances and does not execute the operation.
func (m Machine[S]) Enabled(state S, action Action) bool { return m.engine().Enabled(state, action) }

// Interchangeable declares that any permutation of these actors and
// their associated data preserves the behavior and checks of m. With
// Symmetry enabled an unstarted actor waits for earlier unstarted peers
// in the group that can run, so first steps follow registration order.
// Later steps remain unrestricted. ReductionDPOR ignores this order and
// uses only the canonical key. Only use this for roles with no distinguished
// member, priority or ordering by actor ID.
//
// Set Actors, Offer and Unstarted before calling it. The first-entry
// rule keeps the Offer and Unstarted passed in here, so replacing them
// later does not change it. It panics if the group has fewer than two
// actors or lies outside 0..Actors-1, or if Offer or Unstarted is nil.
func (m Machine[S]) Interchangeable(first, count int) Machine[S] {
	e := m.engine().Interchangeable(first, count)
	m.Canonical, m.Representative = e.Canonical, e.Representative
	m.settings = search.SettingsOf(&e)
	return m
}

// BindObservers registers read-only pointer equivalents of the current
// callbacks for compact searches. Replacing a callback disables its observer.
func (m *Machine[S]) BindObservers(o Observers[S]) {
	e := m.engine()
	e.BindObservers(o)
	m.settings = search.SettingsOf(&e)
}

// Plan pairs a machine with a goroutine implementation. Setup must
// recreate the initial state, checks and actors for each path.
type Plan[S comparable] struct {
	Machine[S]
	Setup func(*native.Scheduler, S, func(S) error)
}

// Test searches the plan's value machine.
func (p Plan[S]) Test(t *testing.T, opts Options) Stats {
	t.Helper()
	return p.Search(t, opts)
}

// Replay runs Setup on real goroutines. It checks Check, CheckTransition,
// Terminal and Eventually on the snapshots passed to the check callback.
// A plan with Responses cannot be replayed this way.
func (p Plan[S]) Replay(t *testing.T, opts Options) Stats {
	t.Helper()
	return search.Plan[S]{Machine: p.engine(), Setup: p.Setup}.Replay(t, opts)
}

// Response requires Then to hold at or after each state where When holds.
type Response[S comparable] = search.Response[S]

// Mutation describes reversible in-place transitions for Options.Compact.
type Mutation[S comparable] = search.Mutation[S]

// Observers inspect a compact state without modifying or retaining it.
type Observers[S comparable] = search.Observers[S]

// Journal stores immutable values and the undo stack for one traversal.
type Journal = search.Journal

// Access describes the resources an operation reads and writes through
// the next scheduling point. Set Unknown if the sets may be incomplete.
type Access = search.Access

// LockState records whether a controlled mutex is locked.
type LockState = search.LockState

// Waiters records the actors waiting for notification on a condition.
type Waiters = search.Waiters

// Choice identifies a scheduled step by actor, label and variant.
// Actor -1 advances the clock by Delay.
type Choice = search.Choice

// Stats counts runs, steps and states and reports whether the search finished.
type Stats = search.Stats

// Options controls exploration. The zero value merges equal states and
// allows up to 1000 steps per path. Use Exhaustive to explore every path.
type Options = search.Options

// Failure records the path and cause of a failed search.
type Failure = search.Failure

// Reduction selects how the search skips equivalent orderings.
type Reduction = search.Reduction

// Checkpoint saves an unfinished serial search. Set ID to identify the
// machine, checks and configuration. Resume with a fresh budget.
type Checkpoint = search.Checkpoint

// Action matches scheduled steps, including individual Choose outcomes.
type Action = search.Action

// StateGraph records a bounded view of a serial search for WriteSVG.
type StateGraph = search.StateGraph

const (
	ReductionNone         = search.ReductionNone
	ReductionPartialOrder = search.ReductionPartialOrder
	ReductionDynamicOrder = search.ReductionDynamicOrder
	ReductionDPOR         = search.ReductionDPOR
	ReductionEntry        = search.ReductionEntry
)

// TrackArray registers a fixed array as a tree of component IDs. Changing
// one element updates only the nodes between that leaf and the root.
// Elem must not hold floats or interfaces, which can be unequal to
// themselves.
func TrackArray[Elem comparable](j *Journal, data []Elem) { search.TrackArray(j, data) }

// TrackLane registers an actor's frame and its private array element as
// one part. Only that actor may access the element during a step. Both
// values must meet the same requirements as TrackPart.
func TrackLane[Frame, Elem comparable](j *Journal, frame *Frame, elem *Elem) {
	search.TrackLane(j, frame, elem)
}

// TrackPart assigns a local ID to each distinct value of *ptr. The journal
// uses these IDs to restore previous values. Value must not hold floats
// or interfaces, which can be unequal to themselves.
func TrackPart[Value comparable](j *Journal, ptr *Value) { search.TrackPart(j, ptr) }

// StorageStats estimates retained snapshot, symmetry and transition data in bytes.
type StorageStats = search.StorageStats

// Witness describes the first path to a coverage goal and a shorter replay.
type Witness = search.Witness

// Change records a field's values before and after a step.
type Change = search.Change

// Event describes one step in the diagnostic replay of a failure.
type Event = search.Event

// WaitEdge links a blocked actor to a synchronization object.
type WaitEdge = search.WaitEdge

// Deadlock identifies an unfinished actor with no possible next step.
type Deadlock = search.Deadlock

// Violation describes a failed invariant, assertion or contract.
type Violation = search.Violation

// Fault records a runtime failure with its location and message.
type Fault = search.Fault

// ProgressError reports a path or cycle that violates a progress condition.
type ProgressError = search.ProgressError

// PathLimit reports a path that needs more than MaxSteps operations.
type PathLimit = search.PathLimit

// PanicFailure records a panic and the stack of the goroutine that panicked.
type PanicFailure = search.PanicFailure

// Profile counts work done by a native replay.
type Profile = search.Profile

// Schedule encodes a path for Options.Schedule. An empty non-nil path
// replays zero steps. A nil path leaves the schedule unspecified.
func Schedule(path []Choice) string { return search.Schedule(path) }

// ErrStorageLimit means the machine exceeded Options.MaxBytes.
var ErrStorageLimit = search.ErrStorageLimit

// Location renders a source location and frame for Machine.Site.
func Location(site string, frame any) string { return search.Location(site, frame) }

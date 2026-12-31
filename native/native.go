// Package native explores schedules of real goroutines. Each path runs
// in a fresh synctest bubble. Mark scheduling points with Actor.Step and
// Actor.Choose. Use Check to run a schedtest scenario, or Search for
// direct access to the scheduler.
package native

import (
	"io"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// Profile counts setups, replayed steps, checks and snapshot work. Use a
// fresh profile for each search.
type Profile = search.Profile

// Stats counts runs, steps and states and reports whether the search finished.
type Stats = search.Stats

// Choice identifies a scheduled step by actor, label and variant.
// Actor -1 advances the clock by Delay.
type Choice = search.Choice

// Options controls the search. Use Trace to inspect complete paths or
// Schedule to replay one path. Exact compares snapshot bytes. Audit checks
// the state encoding without pruning.
type Options = search.Options

// Failure records the path and cause of a failed search.
type Failure = search.Failure

// Check runs setup on real goroutines and fails t on the first error.
// Use the same setup with schedtest.Check to compare compiled execution.
func Check(t *testing.T, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	return Search(t, forScenario(setup), opts)
}

// Locked holds mu while taking a native snapshot. Use the same mutex
// that protects the fields read by encode.
func Locked(mu sync.Locker, encode func(*State)) func(*State) {
	return func(s *State) {
		mu.Lock()
		defer mu.Unlock()
		encode(s)
	}
}

// WriteScenario writes a Go test that replays a native failure against
// the named scenario in the same package.
func WriteScenario(w io.Writer, pkg, test, setup string, f *Failure) error {
	return search.WriteNativeScenario(w, pkg, test, setup, f)
}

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

// PanicOrigin identifies the callback or actor that raised a panic.
type PanicOrigin = search.PanicOrigin

const (
	CallbackPanic  = search.CallbackPanic
	ActorPanic     = search.ActorPanic
	ActorAssertion = search.ActorAssertion
	CleanupPanic   = search.CleanupPanic
)

// Action matches scheduled steps, including individual Choose outcomes.
type Action = search.Action

// StateGraph records a bounded view of a serial search for WriteSVG.
type StateGraph = search.StateGraph

// Reduction selects which equivalent orderings a search can skip.
type Reduction = search.Reduction

// Checkpoint saves an unfinished serial search. Reuse it with the same
// machine and a fresh time or path budget until Done returns true.
type Checkpoint = search.Checkpoint

// LockState records whether a controlled mutex is locked.
type LockState = search.LockState

// Waiters records actors waiting for notification on a condition.
type Waiters = search.Waiters

// Schedule encodes a path for Options.Schedule. An empty non-nil path
// replays zero steps. A nil path leaves the schedule unspecified.
func Schedule(path []Choice) string { return search.Schedule(path) }

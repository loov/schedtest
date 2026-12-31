package schedtest

import (
	"fmt"
	"path/filepath"
	"runtime"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
)

// Scenario is shared with [native.Scenario]. It registers actors with Go or Group and checks with Invariant,
// Eventually, LeadsTo and Cover. The same setup works with native.Check
// when it uses only operations supported by real goroutines.
type Scenario = native.Scenario

// Actor is shared with [native.Actor]. Use Step to mark a scheduling point,
// Choose or ChooseNamed to branch, and Fatal or Fatalf to fail a path.
type Actor = native.Actor

// Transition checks a pair of observations around every scheduled step.
// Return a self-contained value such as an integer or a struct of counters.
// Both callbacks must be read-only.
func Transition[T comparable](s *Scenario, observe func() T, valid func(before, after T) bool) {
	_, file, line, _ := runtime.Caller(1)
	if valid == nil {
		panic(search.Misuse("schedtest: nil transition callback"))
	}
	native.Transition(s, observe, func(before, after T) error {
		if !valid(before, after) {
			return Violation(fmt.Sprintf("%s:%d", filepath.Base(file), line))
		}
		return nil
	})
}

// ModelState identifies an immutable snapshot within one [Compiled] machine.
type ModelState = search.ModelState

// ModelMode controls how a scenario stores and checks states.
type ModelMode = search.ModelMode

const (
	ModelOptimized = search.ModelOptimized // share storage and merge equal states
	ModelReference = search.ModelReference // store a full copy for each prefix
	ModelCompare   = search.ModelCompare   // compare both implementations at each prefix
)

// LookupPredicate returns the condition registered by Scenario.Predicate
// or Scenario.Cover and whether it exists. Call the condition only with
// states from m. It reads the saved state without advancing the schedule.
func LookupPredicate(m Compiled, name string) (func(ModelState) bool, bool) {
	return search.LookupPredicate(modelMachine(m), name)
}

// Options controls a search. The zero value allows up to 1000 steps per
// path. Use Schedule to replay one path or Trace to inspect each path.
// See the [search guide] for limits, reductions and progress checks.
//
// [search guide]: https://github.com/loov/schedtest/blob/main/docs/search.md
type Options = search.Options

// Reduction selects which equivalent orderings a search can skip.
type Reduction = search.Reduction

const (
	ReductionNone         = search.ReductionNone         // no order reduction unless Auto selects one
	ReductionPartialOrder = search.ReductionPartialOrder // use declared access sets
	ReductionDynamicOrder = search.ReductionDynamicOrder // try both orders to detect independence
	ReductionDPOR         = search.ReductionDPOR         // backtrack on conflicting accesses
	ReductionEntry        = search.ReductionEntry        // start independent actors in order
)

// Stats counts runs, steps and states. Complete reports whether the
// search finished without a failure, limit or explicit replay.
type Stats = search.Stats

// StorageStats estimates retained snapshot, symmetry and transition data in bytes.
type StorageStats = search.StorageStats

// ErrStorageLimit means the machine exceeded Options.MaxBytes.
var ErrStorageLimit = search.ErrStorageLimit

// Checkpoint saves an unfinished serial search. Reuse it with the same
// machine and a fresh time or path budget until Done returns true.
type Checkpoint = search.Checkpoint

// StateGraph records a bounded view of a serial search for WriteSVG.
type StateGraph = search.StateGraph

// Action matches scheduled steps, including individual Choose outcomes.
type Action = search.Action

// Choice identifies a step by actor, label and variant. Actor -1 advances
// the clock by Delay.
type Choice = search.Choice

// Schedule encodes a path for Options.Schedule or -schedtest.replay.
// A non-nil empty path encodes as "[]" to replay zero steps. A nil
// path leaves the schedule unspecified.
func Schedule(path []Choice) string { return search.Schedule(path) }

// Witness describes the first path to a coverage goal and a shorter replay.
type Witness = search.Witness

// Failure records the path and cause of a failed search. Use errors.As
// with *Failure to inspect the replay, or errors.Is to check the cause.
type Failure = search.Failure

// Deadlock identifies an unfinished actor with no possible next step.
type Deadlock = search.Deadlock

// Fault records a runtime failure with its location and message.
type Fault = search.Fault

// Limitation means the model could not run a path. It says nothing about
// the correctness of the code under test.
type Limitation = search.Limitation

// ProgressError reports a path or cycle that violates a progress condition.
type ProgressError = search.ProgressError

// Violation describes a failed invariant, assertion or contract.
type Violation = search.Violation

// Event describes one step in the diagnostic replay of a failure.
type Event = search.Event

// Change records a field's values before and after a step.
type Change = search.Change

// WaitEdge links a blocked actor to a synchronization object.
type WaitEdge = search.WaitEdge

// NativeReplay compares a compiled failure with its replay on real goroutines.
type NativeReplay = search.NativeReplay

// Location renders the selected frame before a step, including unchanged
// locals. Separate the actor label from the source with " ./", as in
// "worker ./queue.go:42".
func Location(site string, frame any) string { return search.Location(site, frame) }

// MinimizeInputs tries smaller inputs that reproduce the same failure.
// For each input, run must build a fresh model and return its Explore error.
func MinimizeInputs[Case comparable](input Case, smaller func(Case) []Case, run func(Case) error) (Case, error) {
	return search.MinimizeInputs(input, smaller, run)
}

// Package machine explores schedules of handwritten state machines.
//
// Put the entire state in a comparable value. Supply Offer to list the
// choices for an actor and Resume to return the next state for one choice.
// Call Machine.Search to fail a test on the first error, or Machine.Explore
// to inspect the result.
package machine

import "github.com/loov/schedtest/internal/search"

type Machine[S comparable] = search.Machine[S]
type Plan[S comparable] = search.Plan[S]
type Response[S comparable] = search.Response[S]
type Mutation[S comparable] = search.Mutation[S]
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

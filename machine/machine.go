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
type Journal = search.Journal
type Access = search.Access
type LockState = search.LockState
type Waiters = search.Waiters

type Choice = search.Choice
type Stats = search.Stats
type Options = search.Options
type Failure = search.Failure
type Reduction = search.Reduction
type Checkpoint = search.Checkpoint
type Action = search.Action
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

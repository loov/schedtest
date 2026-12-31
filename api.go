package schedtest

import "github.com/loov/schedtest/internal/search"

type Action = search.Action
type Actor = search.Actor
type Change = search.Change
type Checkpoint = search.Checkpoint
type Choice = search.Choice
type Deadlock = search.Deadlock

var ErrStorageLimit = search.ErrStorageLimit

type Event = search.Event
type Failure = search.Failure
type Fault = search.Fault
type Limitation = search.Limitation

const ModelCompare = search.ModelCompare

type ModelMode = search.ModelMode

const ModelOptimized = search.ModelOptimized
const ModelReference = search.ModelReference

type ModelState = search.ModelState
type NativeReplay = search.NativeReplay
type Options = search.Options
type ProgressError = search.ProgressError
type Reduction = search.Reduction

const ReductionDPOR = search.ReductionDPOR
const ReductionDynamicOrder = search.ReductionDynamicOrder
const ReductionEntry = search.ReductionEntry
const ReductionNone = search.ReductionNone
const ReductionPartialOrder = search.ReductionPartialOrder

type Scenario = search.Scenario
type Script = search.Script
type StateGraph = search.StateGraph
type Stats = search.Stats
type StorageStats = search.StorageStats
type Violation = search.Violation
type WaitEdge = search.WaitEdge
type Witness = search.Witness

// Compiled is a reusable scenario returned by Compile.
type Compiled = search.Machine[ModelState]

func LookupPredicate(m Compiled, name string) (func(ModelState) bool, bool) {
	return search.LookupPredicate(m, name)
}
func Transition[T comparable](s *Scenario, observe func() T, valid func(before, after T) bool) {
	search.Transition(s, observe, valid)
}
func Schedule(path []Choice) string          { return search.Schedule(path) }
func Location(site string, frame any) string { return search.Location(site, frame) }
func MinimizeInputs[Case comparable](input Case, smaller func(Case) []Case, run func(Case) error) (Case, error) {
	return search.MinimizeInputs(input, smaller, run)
}

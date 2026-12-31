//go:build schedtest_ssa

package schedtest

import "github.com/loov/schedtest/internal/search"

type Machine[S comparable] = search.Machine[S]
type Mutation[S comparable] = search.Mutation[S]
type Observers[S comparable] = search.Observers[S]
type Response[S comparable] = search.Response[S]
type Journal = search.Journal
type Access = search.Access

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

// BindLanes records the original declaration independently of
// which rows the generated search can actually merge.
func BindLanes[S comparable](m *Machine[S], first, count int, transfers func(S, int, func(int, int, int)), pinned func(*S) bool) {
	search.BindLanes(m, first, count, transfers, pinned)
}

// BindEntry takes the compiler's proof that the actor's first step
// only moves its private PC. The proof covers the generated callbacks
// and initial state. Without it, explore the full graph.
func BindEntry[S comparable](m *Machine[S], independent func(int) bool) {
	search.BindEntry(m, independent)
}

// BindLabels initializes a typed machine with the active actor names
// for scripts and replay and an empty workspace for repeated searches.
func BindLabels[S comparable](m *Machine[S], labels []string) { search.BindLabels(m, labels) }

// BindChoices associates each suspended ChooseNamed with its options.
// Entry, numeric choices and ordinary steps have no option names.
func BindChoices[S comparable](m *Machine[S], options func(S, int) []string) {
	search.BindChoices(m, options)
}

func BindPredicate[S comparable](m *Machine[S], name string, holds func(S) bool, cover bool) {
	search.BindPredicate(m, name, holds, cover)
}

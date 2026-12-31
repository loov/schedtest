package schedtest

import (
	"testing"

	"github.com/loov/schedtest/internal/search"
)

type modelMachine = search.Machine[ModelState]

// Compiled is a reusable scenario returned by [Compile]. A value copy
// can have its own checks. The copies share immutable model states.
// Initial, Offer and Resume let callers step through individual choices.
type Compiled modelMachine

func compiledResult(m modelMachine, err error) (Compiled, error) { return Compiled(m), err }

// Search explores the scenario and fails t on the first error.
func (m Compiled) Search(t testing.TB, opts Options) Stats {
	t.Helper()
	return modelMachine(m).Search(t, opts)
}

// Explore searches without a testing handle. Use errors.As to extract
// a *Failure when a schedule fails.
func (m Compiled) Explore(opts Options) (Stats, error) { return modelMachine(m).Explore(opts) }

// Explain describes the storage and search strategy selected for opts.
func (m Compiled) Explain(opts Options) string { return modelMachine(m).Explain(opts) }

// Enabled reports whether any choice in state matches action.
func (m Compiled) Enabled(state ModelState, action Action) bool {
	return modelMachine(m).Enabled(state, action)
}

// Interchangeable declares that permuting count actors starting at first
// preserves behavior and checks. With Symmetry, their first steps can
// then run in registration order.
func (m Compiled) Interchangeable(first, count int) Compiled {
	return Compiled(modelMachine(m).Interchangeable(first, count))
}

// ActorID returns the scheduler slot of a uniquely named actor. Use
// name[index] for a group member. Dynamic actors have no fixed slot.
func (m Compiled) ActorID(name string) (int, error) { return modelMachine(m).ActorID(name) }

// ReplayNative checks failure on the original machine, then runs the
// real scenario following the recorded actor entries, steps and choices.
// Keep the initial state and callbacks unchanged. Use only when external
// calls are safe to repeat and actors can stop at explicit steps.
func (m Compiled) ReplayNative(t *testing.T, failure error) (NativeReplay, error) {
	t.Helper()
	return modelMachine(m).ReplayNative(t, failure)
}

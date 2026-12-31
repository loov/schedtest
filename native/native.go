// Package native explores schedules of real goroutines. Each path runs
// in a fresh synctest bubble. Mark scheduling points with Actor.Step and
// Actor.Choose. Use Check to run a schedtest scenario, or Search for
// direct access to the scheduler.
package native

import (
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

type Scenario = search.Scenario
type Actor = search.Actor
type Scheduler = search.Scheduler
type Timer = search.Timer
type Mutex = search.Mutex
type Cond = search.Cond
type Fragment = search.Fragment
type State = search.State
type Encoder = search.Encoder
type Profile = search.Profile
type Stats = search.Stats
type Choice = search.Choice
type Options = search.Options
type Failure = search.Failure

// Check runs setup on real goroutines and fails t on the first error.
// Use the same setup with schedtest.Check to compare compiled execution.
func Check(t *testing.T, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	return search.Test(t, setup, opts)
}

// Explore runs the same search as Check and returns its first failure.
func Explore(t *testing.T, setup func(*Scenario), opts Options) (Stats, error) {
	t.Helper()
	return search.Explore(t, setup, opts)
}

// Search calls setup once per path with direct access to the scheduler.
// Create fresh state in setup. Run tests serially because Search sets
// GOMAXPROCS to one for the duration of the search.
func Search(t *testing.T, setup func(*Scheduler), opts Options) Stats {
	t.Helper()
	return search.Search(t, setup, opts)
}

// Locked runs encode under mu when the scheduler takes a snapshot.
func Locked(mu sync.Locker, encode func(*State)) func(*State) {
	return search.Locked(mu, encode)
}

# Write your first test

Two callers each increment the same counter once. After both return,
the count must be two. A sequential test misses the case where both
callers read zero.

## Run a passing test

From a schedtest checkout, run `go test -v ./examples/basic` to try
[the counter test](../examples/basic/counter_test.go). To run it in
your own module, [install schedtest](../README.md) and save the code
below as `counter/counter_test.go`.

```go
package counter

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// Counter counts completed increments.
type Counter struct {
	mu sync.Mutex
	n  int
}

// Add holds the lock across both the read and the write.
func (c *Counter) Add() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
}

// TestCounter checks that every completed call contributes one increment.
func TestCounter(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			var c Counter
			done := 0
			s.Group("add", 2, func(*schedtest.Actor) {
				c.Add()
				done++
			})
			s.Invariant(func() bool { return c.n == done })
		}, schedtest.Options{})
	})
}
```

Run `go test -v` in the `counter` directory. Look for
`compiled scenarios` and `PASS` in the log.

## Decide what belongs in the scenario

**Create shared state in setup.** The function passed to `Check` describes
one scenario. Both callers use the same `c` and `done`. Putting `c` inside
the actor would give each caller its own counter. Putting it outside setup
would capture state that the model cannot copy into the scenario.

**Give each caller an actor.** `s.Group("add", 2, fn)` registers two
actors that run the same function. The scheduler chooses which one goes
first. When callers do different jobs, use one `s.Go` per job, as in
the [producer and consumer](../examples/channel/channel_test.go).

**Check a rule that holds along the way.** An invariant runs after
each step. A check for `c.n == 2` would fail before the second call.
Instead, `done` counts returned calls. The expected count starts at zero
and rises by one each time a caller returns. Keep the invariant read-only.

## Find a place where callers can switch

The scheduler can pause an actor at entry and before it acquires a
mutex. In this example, after the actor gets the lock it increments
`c.n`, releases the lock, returns from `Add` and increments `done` in
the same step. The other caller can go next.

Replace `Add` and its comment with this version.

<!-- doccheck: replaces, fails -->
```go
// Add releases the lock between the read and the write.
func (c *Counter) Add() {
	c.mu.Lock()
	n := c.n
	c.mu.Unlock()

	c.mu.Lock()
	c.n = n + 1
	c.mu.Unlock()
}
```

Run the test again. Both callers can now read zero before either
acquires the lock a second time. The invariant catches the lost update.

```text
invariant failed at counter_test.go:37
```

The [numbered steps](replay.md) show which call changed the count
and which changed only `done`. Restore the original `Add` and rerun
the test.

The position of `done++` matters. Inserting a scheduling point between
`Add` and `done++` would let the invariant see a new count before the
test records the return. When adapting this pattern, check which
operations can [pause an actor](model.md#what-runs).

## Vary the input

To try two and three callers, replace `TestCounter` with this version. `CheckCase`
copies the input into setup. The outer loop belongs to the Go test,
so the scenario receives the caller count as an argument.

<!-- doccheck: replaces -->
```go
func TestCounter(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, callers := range []int{2, 3} {
			stats := schedtest.CheckCase(t, callers, func(s *schedtest.Scenario, n int) {
				var c Counter
				done := 0
				s.Group("add", n, func(*schedtest.Actor) {
					c.Add()
					done++
				})
				s.Invariant(func() bool { return c.n == done })
			}, schedtest.Options{})
			t.Logf("%d callers, %d states, complete=%t", callers, stats.States, stats.Complete)
		}
	})
}
```

Run with `go test -v` to see the two results. Both should report
`complete=true`. The search can skip a state it already explored.
Completing the search covers these inputs and the scheduling points
the runner models.

Try `schedtest.Options{MaxRuns: 1}`. A passing run can now report
`complete=false` because it stopped with more choices to try. Remove
the limit to search both cases fully. To replay a failure, run just
the failing input so the schedule applies to one scenario.

## Test your own method

Pick two calls that compete for a queue slot or the last available seat.
What result would prove something went wrong? If several outcomes are
valid, check them against a [sequential specification](linear.md).

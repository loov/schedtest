# Write your first test

Suppose you maintain a counter. A test that calls `Add` twice in a row
passes. Can two callers lose an increment when their calls overlap?

Start with the smallest case that could expose the bug. Two callers
each make one call. After both return, the count should be two.

## Run a passing test

With Go 1.26 or later, follow the [installation instructions](../README.md)
and save this file as `counter_test.go` in a new `counter` package.
Or run `go test -v ./examples/basic` in the repository to try
[the same check](../examples/basic/counter_test.go).
[`Run`](compiled-overlay/boundary.md) builds a compiled test binary
and runs the callback there. Put setup and checks in the callback.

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

Run `go test -v -run '^TestCounter$'` in the package directory. The log
should say `compiled scenarios` and the test should pass.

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

Follow the [numbered steps](replay.md) to see which call changed
the count and which call only changed `done`. Restore the original `Add` and run the
whole test again without the replay flag.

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

## Try your own code

Put the test in the package that defines the method. Keep the method
as written. Pick two calls that share something, such as a queue slot
or the last available seat. Write down what would prove the calls went
wrong. If you need to check which results are possible for overlapping
calls, try a [sequential specification](linear.md).

If the test behaves differently than you expected, see
[troubleshooting](troubleshooting.md).

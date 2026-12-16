# schedtest

schedtest finds concurrency bugs in Go and reproduces them with a single
test command. A counter can lose an update or a queue can lose a wakeup
only when goroutines run in a particular order. A stress test might
never try that order.

Describe each goroutine as an actor and say what must stay true. At each
scheduling point, schedtest tries the runnable actors in turn and
follows where each choice leads. Where it can, it copies the program
state at operations such as locking a mutex and skips states it has
already explored. If a check fails or the actors deadlock, it prints a schedule
you can replay.

Requires Go 1.26 or later. Run `go get github.com/loov/schedtest` in
your module.

## Find a lost update

This counter reads and writes under separate locks. Save it as
`counter_test.go` and run `go test`.

<!-- doccheck: fails -->
```go
package counter

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type Counter struct {
	mu sync.Mutex
	n  int
}

func (c *Counter) Add() {
	c.mu.Lock()
	n := c.n
	c.mu.Unlock()

	c.mu.Lock()
	c.n = n + 1
	c.mu.Unlock()
}

func TestCounter(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var c Counter
		done := 0
		s.Group("add", 2, func(*schedtest.Actor) {
			c.Add()
			done++
		})
		s.Invariant(func() bool { return c.n == done })
	}, schedtest.Options{})
}
```

`Check` runs `Add` as written. The two actors call it, and the invariant
says the count must match the number of calls that returned. The test
fails.

```text
--- FAIL: TestCounter (0.00s)
    counter_test.go:26: schedtest: interpreted runner
    counter_test.go:26: schedtest: path 3: invariant failed at counter_test.go:33
        steps: 0:add/0, 0:lock/0, 1:add/0, 1:lock/0, 0:lock/0, 1:lock/0
        reduced from 3 to 2 actor switches
          1. 0:add/0 counter_test.go:30 TestCounter$1$1  c.Add()
          2. 0:lock/0 counter_test.go:16 Add  c.mu.Lock() ← counter_test.go:30 TestCounter$1$1  c.Add() [lock c.mu@1] [unlock c.mu@1]
          3. 1:add/0 counter_test.go:30 TestCounter$1$1  c.Add()
          4. 1:lock/0 counter_test.go:16 Add  c.mu.Lock() ← counter_test.go:30 TestCounter$1$1  c.Add() [lock c.mu@1] [unlock c.mu@1]
          5. 1:lock/0 counter_test.go:20 Add n=0  c.mu.Lock() ← counter_test.go:30 TestCounter$1$1  c.Add() [lock c.mu@1] [unlock c.mu@1] c.n=0→1 done=0→1
          6. 0:lock/0 counter_test.go:20 Add n=0  c.mu.Lock() ← counter_test.go:30 TestCounter$1$1  c.Add() [lock c.mu@1] [unlock c.mu@1] done=1→2
        replay: -schedtest.replay=0,0,1,1,1,0
```

Each numbered line is one step. It shows the actor and its label, such
as `1:lock/0`, the line where the actor stopped, live locals such as
`n=0`, the caller after `←`, the locks it took and released, and the
fields that changed. In steps 5 and 6 both actors hold `n=0` from their first critical section,
so the second write stores 1 again. To run that schedule again, use

```sh
go test -run '^TestCounter$' -count=1 -args -schedtest.replay=0,0,1,1,1,0
```

Each number selects the actor that takes the next step. Hold the lock
for the whole update and the test passes.

<!-- doccheck: replaces -->
```go
func (c *Counter) Add() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
}
```

## What a passing test means

No order that the search tried broke an invariant or deadlocked. That
covers the scenario you wrote, with its actors and inputs, and nothing
beyond it. A bug that needs a third caller stays hidden in a test with
two.

The interpreted runner behind `Check` pauses at synchronization such as
locks, condition variables, channels and atomics. It treats memory as
sequentially consistent and, by default, runs ordinary loads and
stores between those points without pausing. Run `go test -race` as
well to find data races.

A search can also stop early when it reaches a path or time limit.
`Check` and `Test` return `Stats`, and `Stats.Complete` reports whether
every choice was tried. Keep scenarios small, because the number of
orders grows quickly with each actor and step.

## Where to start

| I want to… | Start with | Guide |
| --- | --- | --- |
| Test existing synchronized methods without changing them | `schedtest.Check` | [Interpreted runner](docs/model.md) |
| Run real goroutines and mark the steps myself | `schedtest.Test` | [Native runner](docs/goroutines.md) |
| Check concurrent calls against a sequential specification | `linear.Spec` | [Linearizability](docs/linear.md) |
| Search a large scenario with a fixed layout faster | `schedgen` | [Generated runner](docs/schedgen.md) |
| Reproduce, shrink or inspect a failure | `-schedtest.replay` | [Replay](docs/replay.md) |
| Bound a search or make it faster | `schedtest.Options` | [Search options](docs/search.md) |

The three runners explore the same scenarios in different ways.

- The **interpreted** runner executes your package's source and copies
  its state at each scheduling point. It needs no changes to your code
  but supports a [subset of Go](docs/model.md#scope).
- The **native** runner starts real goroutines and pauses them at steps
  you mark. It runs any Go code and replays the earlier steps to reach
  each branch.
- The **generated** runner uses Go code that `schedgen` writes for a
  fixed scenario. It is the fastest for small layouts searched many
  times.

[How the runners fit together](docs/architecture.md) compares them in
more detail. The [examples](examples/) range from a two-actor counter to
a row buffer with cancellation and timeouts.

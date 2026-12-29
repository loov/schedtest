# schedtest

schedtest finds concurrency bugs in Go by trying different orders in
which goroutines can run. When a check fails or the goroutines deadlock,
it prints the sequence of steps that led there. You can replay that
sequence with `go test`.

Use Go 1.26 or later. In your Go module, run
`go get github.com/loov/schedtest@main`. To use a local checkout, first run
`go mod edit -replace=github.com/loov/schedtest=/path/to/schedtest`
with the actual checkout path, then `go get github.com/loov/schedtest`.

[Write your first test](docs/first-test.md) · [Examples](examples/README.md) · [Troubleshooting](docs/troubleshooting.md) · [All guides](docs/README.md)

## Find a lost update

This counter takes a lock to read the count and takes it again to write
the new value. Can two calls to `Add` leave the count at one?

Save this as `counter_test.go` in a new package and run `go test`.
The test is meant to fail.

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

[`Run`](docs/compiled-overlay/boundary.md) builds a test binary with
the compiled scenarios and runs the callback there. The function
passed to `Check` describes a **scenario**. Each caller is
an **actor**. Here `Group` gives two actors the same job. The
**invariant** says the counter must match the number of calls that
have returned.

## How the scheduler finds the bug

A **step** lets one actor run until the next point where the scheduler
can switch actors. In this example, each actor has three steps. It
starts, takes the first lock to read, then takes the second lock to
write and return. The invariant runs after each step.

A **schedule** picks the actor for each step. Here is the schedule
schedtest prints for replay.

| Step | Actor 0 | Actor 1 | Counter | Calls returned |
| ---: | --- | --- | ---: | ---: |
| 1 | Start | | 0 | 0 |
| 2 | Read 0 | | 0 | 0 |
| 3 | | Start | 0 | 0 |
| 4 | | Read 0 | 0 | 0 |
| 5 | | Write 1 and return | 1 | 1 |
| 6 | Write 1 and return | | **1** | **2** |

Both actors saved zero. The last write stores one again, so the
counter misses an increment.

<details>
<summary>See the compiled failure report</summary>

```text
--- FAIL: TestCounter (0.00s)
    counter_test.go:27: schedtest: compiled scenarios
    counter_test.go:27: schedtest: path 3: invariant failed at counter_test.go:34
        steps: 0:add[0]/0, 0:lock/0, 1:add[1]/0, 1:lock/0, 1:lock/0, 0:lock/0
        reduced from 3 to 2 actor switches
          1. 0:add[0]/0 add[0] ./counter_test.go:30  s.Group("add", 2, func(*schedtest.Actor) {
          2. 0:lock/0 add[0] ./counter_test.go:16  c.mu.Lock() [lock c.mu@3] [unlock c.mu@3]
          3. 1:add[1]/0 add[1] ./counter_test.go:30  s.Group("add", 2, func(*schedtest.Actor) {
          4. 1:lock/0 add[1] ./counter_test.go:16  c.mu.Lock() [lock c.mu@3] [unlock c.mu@3]
          5. 1:lock/0 add[1] ./counter_test.go:20  c.mu.Lock() [lock c.mu@3] [unlock c.mu@3] c.n=0→1 done=0→1
          6. 0:lock/0 add[0] ./counter_test.go:20  c.mu.Lock() [lock c.mu@3] [unlock c.mu@3] done=1→2
        replay: -schedtest.replay=0,0,1,1,1,0
```

The first failing schedule switched actors three times. The schedule
in `steps` needs only two switches. Step 5 changes both `c.n` and `done`.
Step 6 increments only `done`, since the last caller writes one again.
See [reading a failure](docs/replay.md) for the other fields.

</details>

## Replay and fix it

Read the actor numbers down the table to get `0,0,1,1,1,0`. Copy the
`replay` flag from the test output to run just that schedule.

```sh
go test -run '^TestCounter$' -count=1 -args -schedtest.replay=0,0,1,1,1,0
```

The same test should fail again. Hold the lock for the entire update
so the second caller sees the first caller's write.

<!-- doccheck: replaces -->
```go
func (c *Counter) Add() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
}
```

Run `go test` again without the replay flag. The fixed method takes
one lock, so the old schedule no longer fits. The full search passes.

## How the search avoids repeated work

At each choice the scheduler can try a different actor. Sometimes two
orders lead to the same state. For example, if both actors start before
either takes the first lock, the order in which they started makes no
difference.

```text
           ┌─ start 0 ─ start 1 ─┐
both ready ┤                     ├─ both at the first lock
           └─ start 1 ─ start 0 ─┘
```

From there either actor can take the lock first. The scheduler only
needs to explore those choices once. It compares the shared data and
where each actor stopped, including the local values it still needs.
Two states with the same count can differ if a caller saved a different
value of `n`.

## What a passing test means

No schedule the search tried broke the invariant or deadlocked.
`Stats.Complete` tells you whether the search finished. A time limit,
a path limit or a replay can leave other schedules unexplored. Even a
complete search covers only the actors, inputs and scheduling points
in your scenario.

The model can switch actors at
locks, channel operations and other [scheduling points](docs/model.md#what-runs).
Ordinary loads and stores between them run together. Also run
`go test -race` on tests that use real goroutines to check for data races.

## Where to start

Start with `schedtest.Check` and `schedtest.Options{}` inside
`schedtest.Run`. For repeated searches, call `schedtest.Compile` once
inside the callback and reuse the machine. Keep setup, subtests and
cleanup inside the callback too. The original process builds a child
test binary, so code outside the callback can run twice.

Use [RunBenchmark](docs/compiled-overlay/boundary.md#running-benchmarks)
for benchmarks and [RunWithVariants](docs/compiled-overlay/boundary.md#declaring-source-variants)
for source edits. The [migration guide](docs/schedgen.md) covers
package-wide compilation and the removal of schedgen.

| When you want to… | Try |
| --- | --- |
| Write a test for your own code | [A first test with Check](docs/first-test.md) |
| Vary the inputs | [CheckCase](docs/first-test.md#vary-the-input) |
| Run code the model cannot handle | [Test with real goroutines and explicit steps](docs/goroutines.md) |
| Check whether overlapping calls returned the right results | [A sequential model with linear.Spec](docs/linear.md) |
| Reduce search time | [Search options](docs/search.md) and [compiled benchmarks](docs/compiled-overlay/boundary.md) |

See the [guide index](docs/README.md) for replay, troubleshooting and
how compiled searches and native tests work.

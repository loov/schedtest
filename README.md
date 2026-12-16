# schedtest

schedtest helps you find concurrency bugs in Go and reproduce them with
a single test command. A queue can lose a wakeup or a counter can lose
an update only when two goroutines run in a particular order. A stress
test might never try that order.

Describe each goroutine as an actor and say what must stay true.
At each scheduling point, schedtest tries the runnable actors in turn,
exploring where each choice leads. If a check fails or the actors
deadlock, it prints a schedule you can replay.

Use `Test` to run real goroutines with explicit steps. Use `Check` to
explore supported Go code without adding steps to production methods.
It copies the program state at operations such as locking a mutex or
accessing an atomic variable and skips states it has already explored.
Coverage depends on the scenario and its scheduling points.

Requires Go 1.26 or later. Run `go get github.com/loov/schedtest` in your module.

To see a lost update, save this as `counter_test.go` and run `go test`.

<!-- doccheck: fails -->
```go
package counter

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCounter(t *testing.T) {
	schedtest.Test(t, func(s *schedtest.Scenario) {
		var count, writes int
		s.Group("increment", 2, func(a *schedtest.Actor) {
			a.Step("read")
			old := count
			a.Step("write")
			count = old + 1
			writes++
		})
		s.Invariant(func() bool { return count == writes })
	})
}
```

The test fails when both actors read zero and write one. The log ends
with a replay flag. To run that schedule again, use

```sh
go test -run '^TestCounter$' -count=1 -args -schedtest.replay=0,1,1,0
```

Each number selects an actor. Go controls what happens inside each step.

See the [examples](examples/), [replay guide](docs/replay.md),
[goroutine tests](docs/goroutines.md), [copied methods](docs/model.md),
[concurrent objects](docs/object.md), [generated plans](docs/schedgen.md)
and [search options](docs/search.md).

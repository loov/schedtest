# schedtest

schedtest explores goroutine schedules in Go tests. Each actor runs
until its next step. If an invariant fails, schedtest prints how to replay it.

Requires Go 1.26 or later. Run `go get github.com/loov/schedtest` in your module.

To see a lost update, save this as `counter_test.go` and run `go test`.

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

The test fails when both actors read zero and write one. To replay it, run

```sh
go test -run '^TestCounter$' -count=1 -args -schedtest.replay=0,1,0,1
```

Each number selects an actor. Go controls what happens inside each step.

Use `schedtest.Check(t, setup)` to explore [copied Go code](docs/model.md).
It uses a generated plan when available and otherwise reads the package
source. Unsupported operations fail the test.

See the [examples](examples/), [replay guide](docs/replay.md),
[goroutine tests](docs/goroutines.md), [copied methods](docs/model.md),
[generated plans](docs/schedgen.md)
and [search options](docs/search.md).

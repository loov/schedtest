# Running compiled scenarios with go test

On the research branch, wrap the whole test in `schedtest.RunTest`.
Put setup, assertions, subtests and cleanup inside the function. Run
the package with ordinary `go test`. The branch uses the name RunTest
because [Run](../../run.go) already names the native run type.

```go
package counter_test

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestCounter(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(func(s *st.Scenario) {
			var n int
			s.Group("add", 2, func(a *st.Actor) {
				old := n
				a.Step("pause")
				n = old + 1
			})
			s.Invariant(func() bool { return n <= 2 })
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			stats, err := m.Explore(opts)
			if err != nil || !stats.Complete {
				t.Fatal(stats, err)
			}
		}
	})
}
```

For a single search, use `st.Check(t, setup, st.Options{})` inside
the boundary. An unsupported setup fails at Check or returns an error
from Compile. Calls outside the boundary in the original executable
keep their existing behavior.

## Which code runs twice?

[RunTest](../../boundary.go) delegates one top-level test. The original
process runs that test up to the boundary and waits for the child.
The child enters the same test and runs the callback. Ordinary tests
run only in the original process. A package with no selected RunTest
pays no extra build cost.

| Code | Where it runs |
| --- | --- |
| Package initialization and TestMain | Parent and each child |
| Selected test outside the callback | Parent and its child |
| Callback, including t.Cleanup and t.Run inside it | Selected child only |
| Repeated searches, observers and trace callbacks | Same child as their caller |

Use one boundary per top-level test. Keep external effects inside it.
A database created before the boundary would be opened in both
processes. Changes to globals in one child do not carry over to another
test. A custom TestMain must let the selected test run in the child.
The parent checks both its exit status and a completion record written
after callback cleanup. Missing tests and masked cleanup failures are
errors. A child skip becomes a parent skip.

## Building and binding

The [builder](../../boundary_build.go) loads the active package and
external test files and discovers scenario declarations and literals
from SSA. It does this without executing the tests. Each supported
scenario gets its own declarations in a temporary Go overlay. Rejected
setups keep their diagnostics, so an unsupported map in one scenario
does not prevent running a different scenario in the same package.

The first selected boundary runs `go test -c` with that overlay and
the private `schedtest_ssa` build tag. Concurrent callers wait for
the same build. The parent keeps the executable bytes until the package
process exits and gives each test its own temporary copy. This costs
one executable in memory and one child launch per selected test.
Go's build and test-result caches still apply. A new uncached test
process repeats discovery and requests a build.

[Registration](../../boundary_child.go) uses the source file and line.
Keep each scenario on its own line. The child recognizes absolute and
trimmed package paths. It refuses ambiguous or missing sites. A normal
search uses the emitted typed machine. Compile also provides stable
ModelState identifiers for manual steps, checkpoints and searches
with replaced callbacks. The ID table belongs to that machine and
can grow as those operations discover states. An edited machine loses
the generated compact mutation path.

Go caches the parent's test result. The [input tracker](../../boundary_inputs.go)
uses the child test log to repeat file and environment observations
in the parent. Without this step, changing a variable read only inside
the callback could reuse a stale pass. This relies on Go's internal
test log format. An unrecognized log causes a test failure.

## Scope of the prototype

* Check and Compile support package-local, capture-free setups
  accepted by the [typed emitter](results.md#how-many-setups-can-use-typed-snapshots).
  The default ModelConfig works. Case inputs, nondefault configs,
  linear checks and native projection still need integration.
* The parent narrows each matching `-run` alternative, forwards
  `-skip`, package flags and positional arguments, and controls
  repetition and CPU selection. Output from the child appears under
  its parent test. Child subtests do not have separate parent JSON
  events.
* Build tags, race instrumentation, trimmed paths and absolute
  overlays in GOFLAGS have focused tests. The running binary cannot
  reconstruct every flag supplied to the original go command. In
  particular, direct source overlays and linker overrides can change
  the code seen by the child. Use the same on-disk source for both
  builds. The Go toolchain and source tree must be available.
* Parent coverage and profiling do not automatically include child
  code. A debugger attached to the parent needs to follow the child.
  The existing CLI remains separate. These tests do not establish
  compatibility with its replay and reporting protocol.

The [integration tests](../../boundary_test.go) include an external
package built with traps at plan lookup and both interpreter entry
points. They exercise nested selection, parallel tests, repeated
searches, modified observers, panic propagation and cache invalidation.

```sh
go test -count=1 -run '^Test(RunTest|ChildFilter)' .
GOFLAGS=-race go test -timeout 15m -count=1 -run '^Test(RunTest|ChildFilter)' .
go test -trimpath -tags=boundarytag ./internal/ssac/testdata/boundary/...
```

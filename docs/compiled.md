# Running compiled scenarios with go test

Call `schedtest.Run` once per top-level test. Keep setup, subtests and
cleanup inside its callback. Run the package with `go test`.

| Task | Entry point |
| --- | --- |
| Search once | `Check` inside `Run` |
| Try a table of inputs | [`CheckCases` inside `Run`](#passing-case-inputs) |
| Repeat a search with different options | `Compile` inside `Run`, then use `m.Search` or `m.Explore` |
| Change modeled source | [RunWithVariants](#declaring-source-variants) |
| Time searches | [RunBenchmark](#running-benchmarks) |
| Share one compiled process across a package | [CompiledTestMain](#compile-a-test-package) |

This test compiles a counter once and searches it twice, first with
the default options and then with compact storage and auditing.

```go
package counter_test

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCounter(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			var n int
			s.Group("add", 2, func(a *schedtest.Actor) {
				old := n
				a.Step("pause")
				n = old + 1
			})
			s.Invariant(func() bool { return n <= 2 })
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
			stats, err := m.Explore(opts)
			if err != nil || !stats.Complete {
				t.Fatal(stats, err)
			}
		}
	})
}
```

For a single search, use `schedtest.Check(t, setup, schedtest.Options{})` inside
the callback. For an unsupported setup, `Check` fails the test and
`Compile` returns an error. Both require a compiled test binary.
Native tests using [native.Check](goroutines.md) run directly in Go.

## Which code runs twice?

At [Run](../boundary.go), the parent starts a child and waits. The
child enters the same test and invokes the callback. Selecting only
tests and benchmarks that never call the runner skips the child build.

| Code | Where it runs |
| --- | --- |
| Package initialization and `TestMain` | Parent and each child |
| Selected test outside the callback | Parent and its child |
| Callback, including `t.Cleanup` and `t.Run` inside it | Selected child only |
| Repeated searches, observers and trace callbacks | Same child as their caller |

Use one boundary per top-level test. Keep external effects inside it.
A database created before the boundary would be opened in both
processes. Changes to globals in one child do not carry over to another
test. A custom `TestMain` must let the selected test run in the child.
The parent checks both its exit status and a completion record written
after callback cleanup. Missing tests and masked cleanup failures are
errors. A child skip becomes a parent skip.

With [CompiledTestMain](#compile-a-test-package), the
whole package shares one child. Its tests can share package state just
as they do in a normal Go test run. The file that defines this
`TestMain` is excluded from the child.

## Which compiled code runs?

The [builder](../boundary_build.go) finds setups in Go source without
running the tests. Keep each setup on its own line. The child uses a
[generated lookup](../boundary_index.go) to identify the setup by
source position, then [binds it](../boundary_child.go). The lookup
accepts absolute and trimmed paths and reports missing or ambiguous
positions. An unsupported operation in one setup leaves the other
scenarios available.

The compiler emits [resumable Go](../internal/compiler/general.go) for the
reachable functions. It can also specialize a setup into a machine
with a typed layout. A normal search uses that specialization when
available. Recursion, input-dependent setup, escaping closures and
dynamic goroutines can use [managed frames](architecture.md#managed-state-storage).

Set `Goroutines`, `MaxCallDepth`, `MaxInstructions`, `MaxHeapWords` and
`ReusePools` inside the callback. A nonzero setting selects managed
frames even when a specialization exists. This keeps limits active in
setup and inside helper calls. [Linearizability checks](linear.md)
also use managed frames and retain the test's sequential specification.
See [model options](model.md) for scheduling and [native comparison](replay.md#native-comparison)
for replay on real goroutines.

## Running benchmarks

Wrap a top-level benchmark in [RunBenchmark](../boundary_benchmark.go).
Keep sub-benchmarks inside the callback. Compile once before the loop
to measure repeated searches. This example uses the race package.

```go
func BenchmarkPageHits(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m, err := schedtest.Compile(PageHits)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			m.Search(b, schedtest.Options{})
		}
	})
}
```

The compiled child runs Go's benchmark harness. It handles `b.Loop`,
`b.N`, sub-benchmark filters, `-benchtime`, `-count`, `-cpu`,
`-benchmem` and custom metrics. If you use `b.N`, call `b.ResetTimer()`
after setup. Go can call the callback repeatedly during calibration.
Compilation and child startup are outside the measured interval.

With a child per benchmark, the parent prints the child's results and
skips its own measurement. Verbose and JSON output show that skip.
A missing child, incomplete run or failed benchmark fails the parent.
With [CompiledTestMain](#compile-a-test-package), the child reports
results directly.

## Passing case inputs

Use `CheckCases` inside the boundary to run a table of inputs with
one compiled setup. Each subtest gets fresh state. For a single input
use `CheckCase`, or build a machine with `CompileCase` to explore that
input repeatedly.

An [actor or group name](../internal/compilertest/caseinput/labels_test.go)
can come from the case input. Each registration keeps the name it saw.
A later case cannot change the earlier machine's script or replay sites.
An empty name for the second actor becomes `actor1`. An empty group
name gives its members names such as `[0]` and `[1]`.

```go
package counter_test

import (
	"strconv"
	"testing"

	"github.com/loov/schedtest"
)

func TestChoices(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.CheckCases(t, []int{1, 2, 4}, strconv.Itoa, func(s *schedtest.Scenario, n int) {
			workers := 1
			if n > 2 {
				workers = 2
			}
			s.Group("pick", workers, func(a *schedtest.Actor) {
				if a.Choose("index", n) >= n {
					panic("index out of range")
				}
			})
		}, schedtest.Options{})
	})
}
```

For general input rules, see [table tests](model.md#table-tests).

## Declaring source variants

Use [RunWithVariants](../boundary.go) to run several versions of
a setup in one test. Declare the configurations before the callback.
Choose one inside the callback with `cfg.Check` or `cfg.Compile`. For
fixed inputs, use `cfg.CheckCase`, `cfg.CheckCases` or `cfg.CompileCase`.
The unmodified setup is always available.

```go
package example

import (
	"testing"

	"github.com/loov/schedtest"
)

func width() int { return 2 }
func wide() int  { return 4 }

func choose(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.Choose("slot", width()) })
}

func TestWidths(t *testing.T) {
	cfg := schedtest.ModelConfig{
		Replace: map[string]string{"example.width": schedtest.Replacement(wide)},
	}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}, func(t *testing.T) {
		if got := schedtest.Check(t, choose, schedtest.Options{}); got.Runs != 2 {
			t.Fatal(got)
		}
		cfg.Mode = schedtest.ModelCompare
		if got := cfg.Check(t, choose, schedtest.Options{}); got.Runs != 4 {
			t.Fatal(got)
		}
	})
}
```

With a child per test, both processes construct the configurations. A changed set
fails before the callback starts. Order and duplicate entries do not
matter. Each combination of `Overlay`, `Replace`, `Reject`, `Yield`,
`Sentinels`, `FreshGlobals`, `Pools` and `SharedMemory` selects a layout.
All three model modes can use it. A request for an undeclared
combination fails at compilation. The callback runs once.

* `Overlay` maps existing source paths to file contents. Relative paths
  start at the scenario package. Use the same relative or absolute
  spelling for declaration and use. The key cleans each path and
  keeps relative paths distinct from absolute paths. Edits affect
  only modeled code. A Go call in the callback still uses the original
  package. A package-wide Go overlay changes that host call too.
  See the [comparison test](../compiled_source_variants_test.go).
* [Source binding](../boundary_variant_build.go) follows a named
  setup that moves within an edited file. An anonymous setup can move
  with its package function, method or named package variable.
  The compiler resolves the original declaration, matches the offset
  within it and checks the surrounding declaration byte for byte.
  An edit inside the [setup body](../internal/compilertest/variants/checked.go)
  is allowed. Moving the setup to another variable or inheriting a
  method from an embedded type changes the declaration and fails
  [binding](../boundary_cache_test.go). Use a named setup for
  edits elsewhere in the enclosing declaration. When
  contract rewriting reparses a file, the check uses the rewritten
  bytes that the new offsets address.
  A [named case input](../internal/compilertest/variants/input_test.go)
  can cross an overlay when both package scopes identify the same
  declaration and the type arguments and underlying types match.
  Ordinary and linear cases check pointer shape, field order, array
  lengths, embedding and struct tags. Nested fields can use package
  types from other imports. An alias for `image.Point` matches
  `image.Point`, while a local `Point` with the same fields changes
  the declaration. This distinction also applies to a generic argument
  unused by the fields. The constructor still checks which fields it
  can copy.
* `Replace` can redirect direct calls and known local value methods
  to local functions with matching signatures. A replacement for a
  method takes the receiver first. Each call resolves its original
  target once. Managed frames also support calls through function values.
* `Reject` stops a path when an actor reaches a named direct call.
  The failure includes its source location even if the caller uses
  the result. `Yield` replaces a direct call with no results with one
  scheduling point labeled `yield`, like `runtime.Gosched`. Both
  evaluate their arguments first. These [tests](../internal/compilertest/variants/control_test.go)
  check the choices and failure in a loop and a generic helper.
* `Sentinels` declares error globals for identity comparisons. The
  [compiler](../internal/compiler/sentinel.go) can resolve direct
  equality and `errors.Is` for known nil interfaces, fresh string
  errors and aliases, including `os` and `io/fs` aliases. Two calls
  to `errors.New` with the same text still give different identities.
  Unknown values and user methods need more information. A
  sentinel-only configuration [reuses the ordinary machine](../compiled_source_variants_test.go)
  when analysis proves the setup never consults those declarations.
* `FreshGlobals` runs package initializers in fresh storage before setup.
  `Pools` names the factory for each modeled pool. Declare each factory
  selection once. The [initializer tests](../internal/compilertest/initializers/initial_test.go)
  switch reuse policies within one child and check isolation from host globals.
* Native replay cannot apply source overlays. Use compiled replay for
  edited sources.

The [fixture](../internal/compilertest/variants/setup_test.go)
runs parallel table rows, combines a replacement and a file edit,
and compares direct and indirect calls before and after replacement.

## Compile a test package

For a package with many model tests, move compilation into `TestMain`.
Put it in a [separate test file](../internal/modeltest/boundary_test.go)
such as `boundary_test.go`. Use your package name in place of `counter`.

<!-- doccheck: skip -->
```go
//go:build !schedtest_ssa

package counter

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestMain(*testing.M) {
	schedtest.CompiledTestMain(nil)
}
```

The build constraint leaves this file out of the child. Keep tests,
setups and shared helpers in other files. The child receives the
original test filters and runs the tests together. Tests can call
`Check` and `Compile` directly there. Existing `Run` callbacks work too.

If any test changes the modeled source, replace `nil` with a
`[]schedtest.TestVariant`. Each entry pairs a `Config` with its `Owner`,
the named setup or the function containing its literals. Declare these
configs in `TestMain` even if individual tests call `RunWithVariants`.
Compile time increases with the number of setups and variants.

For a source edit, use [SourceMutation.Config](../source_mutation.go)
to get the same absolute overlay key as `SourceMutation.Run`. Share
the variant declarations with `TestMain` and keep outcome checks in
the tests. See [the package-wide tests](../internal/modeltest/boundary_test.go).

## When does go test rebuild?

Go can reuse a passing test result without running any tests.
Separately, schedtest can reuse the compiled binary and still run the
selected tests. Use `go test -count=1 -v .` to force a run. With a
child per test, the log says whether schedtest built or reused it.

### Compiled binaries

The [binary cache](../boundary_cache.go) keeps the last successful
build for each package directory and set of source variants. Changing
`-run` alone lets you reuse the binary.

The [builder](../internal/gosource/testinputs.go) compares build
settings, including coverage mode, and asks `go list -test -deps -export`
for the build IDs of the parent, the child and their dependencies.
It also checks each edited package so an import used only by an
[overlay](../boundary_cache_test.go) can trigger a rebuild. For CLI
wrappers, the logical filenames and build IDs matter. The temporary
directory used to stage the wrappers can change on every run.

If the dependency list is incomplete or a relative edit could refer
to several packages, schedtest builds without the disk cache. It
checks the inputs again before saving a build. On filesystems with
locking, concurrent builds for one entry wait for each other and
can reuse the first successful result.

The default location is `schedtest/ssa-v1` under the user cache
directory. Set `SCHEDTEST_SSA_CACHE` to an absolute path to put
`ssa-v1` there, or to `off` to disable binary reuse across processes.
Use a private directory you trust. The cache holds executables, and
anyone who can replace one can also replace its checksum. A damaged
or unavailable entry triggers a fresh build. Delete `ssa-v1` to
reclaim the space. `go clean -cache` manages Go's own cache.

### Go test results

With a child per test, the [parent](../boundary_inputs.go) repeats
the file and environment lookups from the child's test log. An
unrecognized log fails the test. With [CompiledTestMain](../boundary_package.go),
the child writes the test log and the parent adds the build inputs.

Both paths track files used only by the child, including directories
where a new file could match a `go:embed` pattern. If Go cannot track
all the build inputs, schedtest prevents reuse of the test result.
For example, a child may import a local replacement outside the
parent module or use an overlay file outside it. The binary can
still be reused if its build inputs match.

## Supported setups and build limits

* `Check`, `Compile`, `CompileLinear` and their case variants support
  local setups that pass model analysis and binding. The builder
  also finds [named setups and function literals](../boundary_imports.go)
  in same-module dependencies loaded from source. These use managed
  frames and the dependency's ordinary Go files. Both builds with and
  without `-trimpath` keep the package in the lookup key. The model
  must be able to reconstruct any captures from those files. For
  example, a factory can return a closed setup, but a testing handle
  supplied only by the importing package has no visible initializer.
  Use [declared variants](#declaring-source-variants) for changes
  to the call graph.
* With a child per test, the parent narrows each matching `-run`
  alternative. It forwards `-skip`, package flags and positional
  arguments, and controls repetition and CPU selection. Output from the child appears under
  its parent test. Child subtests do not have separate parent JSON
  events.
* Build tags, race instrumentation, trimmed paths and absolute
  overlays in GOFLAGS have focused tests. The running binary cannot
  reconstruct every flag supplied to the original go command. In
  particular, direct source overlays and linker overrides can change
  the code seen by the child. Use the same on-disk source for both
  builds. The Go toolchain and source tree must be available.
* With a child per test or benchmark, coverage and profiling flags
  on `go test` measure the parent. Use [schedtest profile](replay.md#profile-a-search)
  to include CPU samples from the child. `CompiledTestMain` forwards
  the test arguments to its single child and builds it with the
  requested [coverage mode](../boundary_fuzz_test.go). Use `-cover` or
  `-coverprofile` for the tested package. `CompiledTestMain` does not
  support `-coverpkg` because Go omits the package selection from the
  test arguments. In both cases, attach a debugger to the child to step
  through the scenario.

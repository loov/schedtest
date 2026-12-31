# Testing the compiler

Run a package with `go test ./internal/compilertest/clock`. Go discovers
the same tests with `go test ./...`. Each [package host](clock/host_test.go)
builds one child binary for all its scenarios. The `variants`
tests run separate children with `RunWithVariants` and `Run` to check
that one test's declared configurations cannot leak into another.

## Choosing a comparison

Ordinary `schedtest.Run` tests exercise the [compiler](../compiler/)
when the setup has a typed layout. A test can pass through managed
frames alone. To require a typed layout, add the setup to a
[typed graph test](../../compiled_memory_test.go). These tests compile
the machine in its package and compare its behavior with managed frames.

To check which setups still compile, run the [coverage test](../../compiled_coverage_test.go)
from the module root.

```sh
SCHEDTEST_STUDY_TYPED=1 go test -count=1 -tags schedtest_ssa -run '^TestTypedCoverage$' -timeout 30m .
```

The test checks examples, model tests and compiler fixtures. It builds
generated Go and checks known negative cases. To detect lost
specializations, set `SCHEDTEST_STUDY_INVENTORY` to an output directory.
On the next run, use a fresh output directory and set
`SCHEDTEST_STUDY_BASELINE` to the previous one.

To check the whole `internal/modeltest` package, run both surveys.
[TestCompiledDeclared](../../compiled_source_variants_test.go) runs
the declared variant groups together. With `SCHEDTEST_STUDY_PACKAGE=all`,
[TestSnapshotPackage](../../compiled_package_test.go) also discovers
and runs the remaining tests and fuzz seeds in the compiled binary.

```sh
SCHEDTEST_STUDY_PACKAGE=all go test -count=1 -tags schedtest_ssa -timeout 1h -run '^Test(SnapshotPackage|CompiledDeclared)$' .
```

## Adding a scenario

Write an ordinary Go test beside the setup to check the public API.
For a graph comparison, give the named setup and expected counts to
[fixturetest](../fixturetest). For example, [the clock tests](clock/graph_test.go)
check every interleaving of two sleeping actors.

```go
fixturetest.Graph(t, Sleepers, fixturetest.Expected{
    States: 67, Steps: 86, Runs: 27, Paths: 32,
})
```

`Runs` counts runs with state merging. `Paths` counts exhaustive runs.
Omit `Paths` when enumeration is too large. The comparison still visits
each reachable state. If the typed layout merges additional states,
explain why and give the difference in `Extra`.

Use `SharedGraph` for shared memory. Both helpers require a typed layout
and compare it with independent managed frames. `RejectAtSource` checks
that a rejected specialization reports a location in the setup file.
Use `RejectCaseAtSource` for a setup with a case input.

For worker symmetry tests, add `fixturetest.WithLanes()` to the host.
[LaneGraph](lanes/partitions_test.go) checks the state and transition
counts before and after reduction. Set `RejectedSwap` to -1 for a
valid symmetry. If a reader can distinguish the workers, give the
index of the first worker in the rejected pair. Both machines must
reject that swap. Use `LaneReplay` to check failing schedules.

When every setup in the package needs a typed layout, pass
`fixturetest.RequireAllSnapshots()` to [the host](effects/host_test.go).
It checks anonymous setups too. Shared memory can still use managed
frames. To check a few named setups without running them, use
`fixturetest.RequireSnapshot(t, setup)`.

## Inspecting a generated layout

Put tests that use private generated fields in `_layout/*_test.go`.
Follow the [slice host](slices/host_test.go) to embed those files.
The host includes them in the child build, where Go can check the field
types. Adding another file needs no change to the host.

To measure snapshot sizes and check for allocations during transitions,
run the graph tests with `SCHEDTEST_STUDY_ALLOCS` set.

```sh
SCHEDTEST_STUDY_ALLOCS=1 go test -v ./internal/compilertest/structcase -run 'Graphs$'
```

For a panic or a specific saved field, inspect each machine directly
as in the [divide test](structcase/_layout/defer_divide_test.go).

## Root probes

Root tests cover anonymous setups in model tests and examples. A
[probe table](../../compiled_model_test.go) builds one binary with a
separate layout for each setup. A row can identify a named setup or
a literal inside a test. Give the table key when the test declares
several scenarios. Each check starts in a fresh process.

For checks that need private fields, embed a Go file from
`_checks` in the driver. The [dispatcher](../../compiled_fixture_test.go) requires
each requested check to run and pass.

## Benchmark binaries

Set `SCHEDTEST_BENCH_DIR` to an existing directory to build search and
frame benchmarks. Each case runs once before the test saves its binary.
Use Go's benchmark flags on the saved binary to collect samples or profiles.

```sh
out=$(mktemp -d)
SCHEDTEST_BENCH_DIR="$out" go test -count=1 -tags schedtest_ssa -run '^TestCompiled(Frame)?Benchmarks$' -timeout 20m .
"$out"/search-*/PageHits.test -test.run='^$' -test.bench='^BenchmarkCompiledSearchPageHits$' -test.benchmem -test.count=10
```

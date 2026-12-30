# Testing the compiler

Run a package with `go test ./internal/compilertest/clock`. Go discovers
the same tests with `go test ./...`. Each [package host](clock/host_test.go)
builds one child binary for all its scenarios. The `variants`
tests run separate children with `RunWithVariants` and `Run` to check
that one test's declared configurations cannot leak into another.

## Choosing a comparison

Ordinary `schedtest.Run` tests exercise the [typed compiler](../typed/)
when the setup has a fixed layout. A test can pass through managed
frames alone. To require a typed layout, add the setup to a
[typed graph test](../../compiled_typed_test.go). These tests compile
the declarations in isolation, link the machine in its package and
compare its behavior with managed frames.

Packages that install `fixturetest.Main` use the original emitter to
test specific layouts, including explicit helper frames. Keep those
tests when changing the reference used by the compiler comparisons.

To check which setups still compile, run the [coverage test](../../compiled_coverage_test.go)
from the module root.

```sh
SCHEDTEST_STUDY_TYPED=1 go test -count=1 -tags schedtest_ssa -run '^TestTypedCoverage$' -timeout 30m .
```

The test checks examples, model tests and compiler fixtures. It flags
lost specializations and unexpected successes for known negative cases.
It checks generated Go without running each scenario.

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
each reachable state. If the fixed layout merges additional states,
explain why and give the difference in `Extra`.

Use `SharedGraph` for shared memory. Both helpers require a fixed layout
and compare it with independent managed frames. `RejectAtSource` checks
that a rejected specialization reports a location in the setup file.
Use `RejectCaseAtSource` for a setup with a case input.

For worker symmetry tests, add `fixturetest.WithLanes()` to the host.
[LaneGraph](lanes/partitions_test.go) checks the state and transition
counts before and after reduction. Set `RejectedSwap` to -1 for a
valid symmetry. If a reader can distinguish the workers, give the
index of the first worker in the rejected pair. Both machines must
reject that swap. Use `LaneReplay` to check failing schedules.

When every setup in the package needs a fixed layout, pass
`fixturetest.RequireAllFixed()` to [the host](effects/host_test.go).
It checks anonymous setups too. Shared memory can still use managed
frames. To check a few named setups without running them, use
`fixturetest.RequireFixed(t, setup)`.

## Inspecting a generated layout

Put tests that use private generated fields in `_layout/*_test.go`.
Follow the [slice host](slices/host_test.go) to embed those files.
The host includes them in the child build, where Go can check the field
types. Adding another file needs no change to the host.

To compare a helper call inline and in a frame, add
`fixturetest.Frame(StackRoots, addDepth)` to
[TestMain](structcase/host_test.go). The compiler checks that the
selected call uses each layout. Give both layouts the same graph
expectations in an [ordinary test](structcase/frame_graph_test.go).

```go
fixturetest.CompareFrames(t, StackRoots, fixturetest.Expected{
    States: 40, Steps: 64, Runs: 26, Paths: 70,
})
```

To compare snapshot sizes and check for allocations during transitions,
run the graph tests with `SCHEDTEST_STUDY_ALLOCS` set.

```sh
SCHEDTEST_STUDY_ALLOCS=1 go test -v ./internal/compilertest/structcase -run 'Graphs$'
```

For a panic or a specific saved field, inspect each machine directly
as in the [divide test](structcase/_layout/defer_divide_test.go).

## Standalone probes

Root tests cover anonymous setups in model tests and examples. A
[probe table](../../compiled_model_test.go) builds one binary with a
separate layout for each setup. A row can identify a named setup or
a literal inside a test. Give the table key when the test declares
several scenarios. Each check starts in a fresh process.

Keep a standalone driver for a custom frame, a saved plan or a check
that needs private fields. These drivers embed the Go sources in
`_checks`. The [dispatcher](../../compiled_fixture_test.go) requires
each requested check to run and pass.

# schedtest guides

## Getting started

1. [Write a counter test](first-test.md) and vary the number of callers.
2. [Replay a lost update](replay.md) to see what each caller read.
3. [Run the examples](../examples/README.md) or [troubleshoot a test](troubleshooting.md).

## Using schedtest

| Task | Guide |
| --- | --- |
| Test existing methods and see where actors can switch | [Compiled model](model.md#what-runs) |
| Reuse a machine or compile an entire test package | [Compiled tests](compiled.md) and [CompiledTestMain](compiled.md#compile-a-test-package) |
| Measure repeated searches | [RunBenchmark](compiled.md#running-benchmarks) |
| Change modeled source or initialization | [RunWithVariants](compiled.md#declaring-source-variants) |
| Try a table of inputs | [CheckCase](first-test.md#vary-the-input) |
| Check whether a Go operation is supported | [Supported Go subset](model.md#scope) |
| Use real goroutines and place the steps myself | [`native.Check`](goroutines.md) |
| Write the state transitions directly | [`machine.Machine`](search.md#write-a-state-machine) |
| Check results against a sequential specification | [Linearizability](linear.md) |
| State preconditions and postconditions next to the code | [Contracts](contracts.md) |
| Save, shorten or inspect a failure | [Replay and diagnostics](replay.md#save-a-failing-run) |
| Limit a search or continue it later | [Search options](search.md#limit-the-work) |
| Check that something eventually happens | [Progress checks](search.md#check-progress) |
| Explore a large number of schedules | [Search strategies](search.md#speed-up-a-value-search) and [model tuning](performance.md) |

## Internals and contributing

- [How the runners fit together](architecture.md) follows the code from
  `Check` to the search.
- [State storage](architecture.md#managed-state-storage) explains
  how the model shares snapshots and preserves pointers.
- [Search algorithms](search.md#equivalent-actors-and-independent-steps)
  show when it is safe to skip an ordering.
- The [compiler](../internal/compiler/compile.go) builds typed snapshots.
  The [block emitter](../internal/compiler/general.go) builds the
  operations for managed frames. Both feed the [test overlay](../boundary_build.go).
- [Compiler tests](../internal/compilertest/) show how to compare a
  specialized layout with managed frames.
- [Checks for changes](architecture.md#checks-for-changes) list the tests,
  fuzz targets and benchmarks for comparing runners.

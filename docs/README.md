# schedtest guides

## Getting started

Use Go 1.26 or later. [Install schedtest](../README.md) in your module.
Call `schedtest.Run` once in a top-level test and put `schedtest.Check`
inside its callback. Run the package with `go test`.

1. [Write your first test](first-test.md). Give two callers a counter,
   check each update and try different numbers of callers.
2. [Read a failure](replay.md). Follow the values each caller saw and
   replay the order that lost an update.
3. [Try another example](../examples/README.md). Pick a channel handoff
   or a one-slot queue. Both run with `go test`.

If a test surprises you, look up the symptom in [troubleshooting](troubleshooting.md).

## Using schedtest

| I want to… | Read |
| --- | --- |
| Test existing methods and see where actors can switch | [Compiled model](model.md#what-runs) |
| Reuse a machine or compile an entire test package | [Compiled tests](compiled-overlay/boundary.md) and [CompiledTestMain](schedgen.md#compile-a-test-package) |
| Measure repeated searches | [RunBenchmark](compiled-overlay/boundary.md#running-benchmarks) |
| Change modeled source or initialization | [RunWithVariants](compiled-overlay/boundary.md#declaring-source-variants) |
| Try a table of inputs | [CheckCase](first-test.md#vary-the-input) |
| Check whether a Go operation is supported | [Supported Go subset](model.md#scope) |
| Use real goroutines and place the steps myself | [Native runner](goroutines.md) |
| Check results against a sequential specification | [Linearizability](linear.md) |
| State preconditions and postconditions next to the code | [Contracts](contracts.md) |
| Save, shorten or inspect a failure | [Replay and diagnostics](replay.md#save-a-failing-run) |
| Limit a search or continue it later | [Search options](search.md#limit-the-work) |
| Check that something eventually happens | [Progress checks](search.md#check-progress) |
| Explore a large number of schedules | [Search strategies](search.md#speed-up-a-value-search) and [model tuning](performance.md) |
| Migrate generated files and direct model calls | [Migration guide](schedgen.md) |

## Internals and contributing

- [How the runners fit together](architecture.md) follows the code from
  `Check` to the search.
- [State storage](architecture.md#managed-state-storage) explains
  how the model shares snapshots and preserves pointers.
- [Search algorithms](search.md#equivalent-actors-and-independent-steps)
  show when it is safe to skip an ordering.
- [The compiler](../internal/ssac/) emits resumable Go for the
  [test overlay](../boundary_build.go).
- [Retirement measurements](compiled-overlay/retirement.md) summarize
  the change to compiled SSA. The [research archive](compiled-overlay.md)
  records the experiments with earlier implementations.
- [Checks for changes](architecture.md#checks-for-changes) list the tests,
  fuzz targets and benchmarks for comparing runners.

# schedtest guides

## Getting started

Use Go 1.26 or later. Run `go get github.com/loov/schedtest` in your
module. Start with `schedtest.Check` and `schedtest.Options{}`.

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
| Test existing methods and see where actors can switch | [Interpreted runner](model.md#what-runs) |
| Try a table of inputs | [CheckCase](first-test.md#vary-the-input) |
| Check whether a Go operation is supported | [Supported Go subset](model.md#scope) |
| Use real goroutines and place the steps myself | [Native runner](goroutines.md) |
| Check results against a sequential specification | [Linearizability](linear.md) |
| State preconditions and postconditions next to the code | [Contracts](contracts.md) |
| Save, shorten or inspect a failure | [Replay and diagnostics](replay.md#save-a-failing-run) |
| Limit a search or continue it later | [Search options](search.md#limit-the-work) |
| Check that something eventually happens | [Progress checks](search.md#check-progress) |
| Explore a large number of schedules | [Search strategies](search.md#speed-up-a-value-search) and [interpreter tuning](performance.md) |
| Generate a plan for a fixed scenario | [Generated runner](schedgen.md) |

## Internals and contributing

- [How the runners fit together](architecture.md) follows the code from
  `Check` to the search.
- [State storage](architecture.md#interpreted-state-storage) explains
  how the interpreter shares snapshots and preserves pointers.
- [Search algorithms](search.md#equivalent-actors-and-independent-steps)
  show when it is safe to skip an ordering.
- [The compiler](../internal/compiler/) turns [scenario declarations](schedgen.md#compile-a-scenario)
  into Go code that can pause and resume each actor.
- [Implementation plan for one compiled SSA backend](compiled-overlay/implementation.md)
  lists missing features, dependencies and tests for retiring `schedgen`
  and the interpreter. The [research plan](compiled-overlay.md) and
  [measurements](compiled-overlay/results.md) explain the design choices.
- [Checks for changes](architecture.md#checks-for-changes) list the tests,
  fuzz targets and benchmarks for comparing runners.

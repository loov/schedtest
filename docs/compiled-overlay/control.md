# Counting loops and direct helpers in typed snapshots

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [compiled execution](../architecture.md#execution) for how loops run today.

All six [loop workloads](../../internal/ssac/testdata/loops/loops_test.go)
now run with both older runners disabled. The largest change was the
helper loop. The region overlay took 67.29 µs per search. The fixed
emitter took 1.89 µs. A search has just two steps, with 2,048 trips
through the loop between them. These results measure execution between
scheduling points. Matching generated plans on larger concurrent
workloads remains a separate [retirement criterion](../compiled-overlay.md#5-retire-both-backends).

## What the compiler proves

* For a [counting loop](../../internal/ssac/loops.go), the loop head
  dominates the tail. One incoming edge supplies a constant initial
  int of 0 or -1. The other supplies that register plus one. A strict
  upper bound guards the body or the back edge. The bound is constant
  or the length of a setup slice whose descriptor no actor can change.
* A single [atomic retry](atomics.md#mutation-checks) can also loop.
  Its header loads a word, compares and swaps against that load and
  exits on success. A failure can only take a read-only path back to
  the load. Both operations suspend on every trip, so a resume can
  span at most the tail and the next header. The pending defers must
  be identical on the first and subsequent trips.
* The compiler multiplies visit bounds for nested loops and sums
  instruction costs across blocks, including helper bodies. When it
  cannot prove the default limit of 1,048,576 instructions, a direct
  scalar actor can [count instructions](../../internal/ssac/testdata/loops/budget_test.go)
  between pauses. This requires a one-to-one mapping to model operations.
  Expanded calls still need a static bound. The limit is fixed.
* Repeated operations must preserve the storage layout. A register
  carried through a loop join must be scalar. The current subset leaves
  out repeated allocations, string growth, channel transfers inside
  loops and most combinations of mutex operations with loops. A
  [balanced Lock and Unlock](../../compiled_lock_loop_test.go) in
  one tail force a pause and leave the mutex free for the next trip. A
  [condition wait](mutexes.md#condition-variables) can end a single
  loop body because Wait suspends on every trip and returns with
  the same mutex held.
* [Setup constants](../../internal/ssac/capture.go) initialize scalar
  fields and array elements in source order. Two overlapping views
  see the last write. A saved pointer to a setup array resolves to
  the corresponding field of the restored world.
* An [arithmetic leaf](../../internal/ssac/leaf.go) must be a same-package
  function with one block, integer or boolean inputs and one such
  result. The compiler checks each generic instance and emits typed Go
  from its SSA. The allowed operations exclude memory access, calls,
  division and shifts. A typed identity function restores variable
  semantics where SSA propagated a constant. For example, converting
  an int variable holding 257 to uint8 yields 1. Writing the same
  conversion with a literal would fail to build. The [call study](calls.md)
  covers helpers with branches, nested calls and suspension points.

## Checking the back edge

A register can be dead for the rest of a loop body and still be needed
on the next trip. The [flow analysis](../../internal/ssac/flow.go)
propagates live sets until they stop growing. A join uses its operands
on the incoming edges. The emitter assigns all the destinations together
so a swap or rotation reads the old values. For each scheduling point
it also follows every reachable block prefix until the next pause.
This includes reads and writes reached only after following a back edge.

The [tests](../../compiled_loop_test.go) compare every prefix with
the default model and Interpret separately. The [graph walk](../../internal/ssac/testdata/fixed/graph.txt)
checks enabled choices and whether prefixes merge in either direction.
The guarded build checks copied, compact with audit and exhaustive
searches, plus partial order, dynamic order and DPOR with Verify.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Six timing workloads, each | 2 | 2 | 1 | 1 |
| Generic arithmetic helpers | 3 | 3 | 1 | 1 |
| Propagated constant wraparound | 2 | 2 | 1 | 1 |
| Branch and swap | 11 | 13 | 3 | 3 |
| Two incrementers and a reset | 71 | 118 | 52 | 140 |
| Two visits to one step | 3 | 3 | 1 | 1 |
| Overlapping initial views | 5 | 7 | 3 | 3 |

The [counter test](../../internal/ssac/testdata/loops/control_test.go)
also runs with SharedMemory and all four reductions in the model.
The fixed machine still uses ordinary scheduling.

### Inline tests

The test overlay now uses the model's source index to locate a
capture-free scenario literal. This lets it check the original Go
test without copying its body into a named fixture. The following
12 setups add 231 exhaustive schedules to the graph comparisons.

| Original setup | Exhaustive schedules |
| --- | ---: |
| TestNarrowIntegers | 1 |
| TestLiveRegisters | 2 |
| TestPhiMoves | 5 |
| TestBranchResult | 3 |
| TestRegisterInputs | 2 |
| TestNonblockingSelect | 6 |
| TestBufferedHandoff, empty | 11 |
| TestIndependentSlots | 90 |
| TestPlainActors | 90 |
| TestDependencies, channel | 11 |
| TestInlineCheck | 4 |
| TestDelivery | 6 |

The [coverage survey](results.md#how-many-setups-can-use-typed-snapshots)
counts successful builds separately. For instance, memoryProbe now
builds, but these tests do not enumerate its entire search.

## Panic replay

The emitter accepts an explicit actor panic with a single boxing use
of a plain integer, boolean or string. It saves the source, message
and concrete type, including the canonical type for byte and rune.
The [test runtime](../../internal/ssac/testdata/fixed/runtime.txt)
exposes the model's existing panic type to the overlay. Direct deferred
unlocks run in reverse order before the actor stops. The journal
restores the panic field on rollback.

[Replay tests](../../internal/ssac/testdata/fixed/panic.txt) compare
the complete typed cause and path in both directions with the default
model, Interpret and ModelCompare. They exercise six payloads under
a mutex and two ways to enter a failing select case. A string and
an integer can display the same payload. Matching the type catches
that distinction.

The [helper tests](../../compiled_panic_helper_test.go) compare 15 case
inputs across TestNativeCasePanic, TestNativeNamedPanic and
TestNativeGenericIdentifier. The compiler follows acyclic void helpers
whose paths all panic, including a terminal deferred call to a
single-block panic helper. A named scalar constant without methods
keeps its concrete type. Integer division and remainder by zero
preserve their source locations across [deferred cleanup](calls.md#runtime-faults-and-recovery).
A direct deferred function can discard the panic at actor exit.
A helper can resume its caller with a [boolean result](calls.md#runtime-faults-and-recovery).

An actor can also defer a [direct panic](../../internal/ssac/repanic.go)
in a local zero-argument function whose only action is to panic with
a scalar constant. It replaces a return, an explicit panic or a
runtime fault. Earlier registrations still run. The [replay checks](../../compiled_repanic_test.go)
compare the final type, location and path across two deferred atomic
stores. They also check recovery on either side of the replacement.
[Scalar payloads](calls.md#reading-a-recovered-value) can also reach
a caller through a captured cell after replacement in a helper.
A [deferred check](../../compiled_expect_panic_test.go) can compare
`recover()` directly with nil and panic with a scalar constant when
the comparison succeeds. A missing-panic check in a helper must be
the first registration so it runs last. The [nil panic](calls.md#reading-a-recovered-value)
itself carries a runtime error. Dynamic replacements and additional
implicit runtime faults remain open.

## Search cost

Median µs per complete search after setup. Every implementation
visited two states in two steps along one path. Regions use the
existing hybrid overlay. Whole uses compiled operations with general
storage. Fixed uses typed snapshots.

| Loop | Model | Regions | Whole | Fixed | Regions → fixed bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Word | 34.22 | 4.11 | 358.54 | 1.95 | 3,220 → 3,044 |
| Narrow | 33.37 | 4.13 | 363.55 | 1.89 | 3,220 → 3,044 |
| Helper | 78.14 | 67.29 | 488.33 | 1.89 | 3,220 → 3,044 |
| Array pointer | 54.55 | 25.92 | 474.76 | 1.59 | 3,220 → 3,780 |
| Slice | 54.76 | 25.93 | 480.26 | 1.61 | 3,220 → 3,780 |
| Nested | 76.43 | 37.91 | 732.91 | 2.92 | 3,220 → 3,780 |

All six fixed searches took 53–97% less time than regions (benchstat,
p < 0.001 each). Allocations fell from 21 to 16. The three searches
with an eight-element array used 17% more bytes.

In separate five-second profiles the region helper spent 93% of
cumulative CPU samples in runFrames. Disassembly of the compiled
actor shows the multiply and add inside the loop with no helper call.
The fixed step accounted for 32% of CPU samples on Helper and 47%
on Nested. Recording visited states in traversal.claim accounted
for 14% and 27% of allocated bytes respectively.

### Warm builds and batches

Building the Helper test binary took 350.62 ms for regions and
447.43 ms for fixed. Starting a fresh process for the first check
took 58.68 and 1.42 ms respectively. The remaining 39.54 ms divided
by the 65.39 µs saving per search predicts roughly 600 searches to
break even. The [batch trials](control-batches.csv) measured fresh
process time at three iteration counts. The last columns add the
single observed build time to each median.

| Helper searches | Region process ms | Fixed process ms | Region with build ms | Fixed with build ms |
| ---: | ---: | ---: | ---: | ---: |
| 100 | 70.26 | 2.77 | 420.88 | 450.20 |
| 600 | 105.04 | 3.92 | 455.66 | 451.35 |
| 2,000 | 206.66 | 6.79 | 557.29 | 454.22 |

The small gap at 600 is sensitive to build variation. These are warm
test builds. They exclude loading and generation, and give no cold
CLI comparison. Generating regions for the whole package took 49 ms.
Emitting just the fixed Helper scenario took 0.37 ms.

## Reproduction

The [480 search samples](control-samples.csv) and 120 batch samples
used df0eeb61, Go 1.27.5, linux/amd64, AMD Ryzen 9 9950X3D2. Run 20
rounds, reversing binary order on alternate rounds. Each search sample
uses a fresh process, a warmup and a 100 ms benchmark target. Other
verification jobs ran on separate cores.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
tests='^TestFixed(Loop|Inline|Initial|Delivery|Panic)$'
go test -count=1 -run "$tests" .
GOFLAGS=-race go test -count=1 -run "$tests" .
CGO_ENABLED=0 GOARCH=386 go test -count=1 -run "$tests" .
out=$(mktemp -d)
SCHEDTEST_STUDY_BENCH="$out" SCHEDTEST_STUDY_LOOPS=1 \
  taskset -c 0-7 go test -timeout 15m -count=1 -v -run '^TestCompiledBenchmarks$' .
benchstat "$out"/bench-*/{region,fixed}.txt
```

For the batch trials run helper.region.test and helper.fixed.test
from internal/ssac/testdata/loops under the same CPU affinity. Measure
elapsed time from launching the process until it exits. Use
-test.run=^$, -test.bench=^BenchmarkStudyhelper$, -test.benchmem
and -test.benchtime=100x, 600x or 2000x. Alternate the order of the
six invocations each round. Collect CPU and allocation profiles in
separate invocations using -test.benchtime=5s.

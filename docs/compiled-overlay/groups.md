# Multiple actor groups and conditional suspension

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [scheduling points](../model.md#what-runs) for the current model.

The [fixed SSA emitter](../../internal/ssac/fixed.go) now accepts
several Go and Group registrations, ordered invariant checks and
acyclic branches in actors and checks. The clearest gain on existing
code is [Restore](../../examples/race/race_sched_test.go). The compiled
runner finds the same overwrite as native goroutines on schedule
`1,0`, reproduces it from the reported failure and accepts `0,1`.

## Search cost

Median µs per complete search, excluding setup and compilation. All
four modes agreed on the merged counts below. The model uses Compile,
regions use the hybrid block overlay, whole compiles operations with
general storage and fixed emits a typed world.

| Scenario | Model | Regions | Whole | Fixed | Model → fixed bytes | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Exchange | 549.69 | 532.12 | 664.42 | 91.48 | 405,429 → 154,486 | 4,387 → 31 |
| Roles | 390.52 | 390.91 | 483.52 | 46.78 | 599,493 → 95,345 | 5,749 → 31 |
| Pop | 145.61 | 144.19 | 198.81 | 24.91 | 189,892 → 35,118 | 1,719 → 27 |

Fixed took 83.4%, 88.0% and 82.9% less time than the model respectively
(benchstat p < 0.001 for each). These three scenarios have no saved
plan. In separate CPU profiles, the visited state lookup and insertion
in claim accounted for 44.3% on Exchange and 52.4% on Pop. Collection
accounted for 4.9% and 5.1% respectively, including callees. Claim
directly allocated 97.6% and 91.0% of sampled bytes. Go escape analysis
reported that the world pointer did not escape through either actor
body, the dispatch function or the collector in either scenario.

### Saved plan comparison

The existing single-group cases provide a regression check on the new
dispatch and liveness analysis. All three paired series stayed below
the [research plan's](../compiled-overlay.md) 1.05 upper bound.

| Workload | Steps | Saved plan µs | Fixed µs | Paired median fixed / plan | Upper 95% |
| --- | ---: | ---: | ---: | ---: | ---: |
| PageHits | 2,804 | 207.65 | 205.10 | 0.989 | 0.999 |
| Latency, full copy | 2,994 | 15,347 | 15,259 | 0.993 | 1.012 |
| Latency, compact | 2,994 | 457.91 | 453.29 | 0.989 | 0.994 |

PageHits used 39 allocations in both modes and compact Latency used
104. The comparison gives no evidence for channel workloads where the
runners disagree about when an actor can run.

## State and control flow

[Each registration](../../internal/ssac/groups.go) owns a contiguous
range of actor IDs and an array of frames sized for its own locals.
An actor can share a label or even a closure with another registration.
Dispatch uses the global ID, then indexes the selected array relative
to the start of the group. The journal binds frames in global ID order.
A single group keeps a direct call.

The emitter follows writes to captured slices across all groups before
choosing the backing sizes. The address width covers the largest private
offset in any group, and nil lies outside every private range. All
groups' movable roots form one shared journal part. A writer can move
a reader's saved pointer without updating the reader's private frame.

[Control flow analysis](../../internal/ssac/flow.go) orders blocks so
that all incoming layouts are available at a join. It walks the blocks
backwards to find which values live past a pause. A phi operand is used
only on the edge that supplies it. The generated parallel assignment
moves the native reference and its snapshot address together.

An optional pause makes a single instruction reachable from several
scheduling points. Each joining block inherits every gate that can
reach it without another pause. Reads and writes in that block count
towards all those gates. A new pause replaces the active gates on
its own path. Cycles still fail at emission because they can repeat a
bounded allocation or run indefinitely between scheduling points.

## Correctness

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Exchange | 405 | 728 | 353 | 2,240 |
| Roles | 235 | 573 | 344 | 5,040 |
| Wide | 8 | 12 | 5 | 6 |
| Pop | 91 | 170 | 89 | 408 |
| Branches | 24 | 40 | 20 | 46 |
| Fork | 8 | 8 | 3 | 3 |

The [native trace check](../../internal/ssac/testdata/slices/traces_test.go)
compares all 7,743 complete schedules in these six cases with the
fixed overlay. It compares actor IDs, labels, variants and occurrence
counts, independent of enumeration order. The earlier graph cases
cover another 582 schedules. The fixed builds trap both legacy runners.
They audit compact rollback and verify partial order, dynamic order
and DPOR against exhaustive search. The reference tests run the same
reductions with SharedMemory and verify the smaller cases exhaustively.

* [Exchange](../../internal/ssac/testdata/fixed/exchange.txt) checks
  every prefix against stable writer IDs. A reader registered before
  the writers can hold the only pointer to a replaced slice element.
* [Roles](../../internal/ssac/testdata/fixed/roles.txt) reuses one
  closure, duplicates an automatically assigned label, checks the
  read and write masks and verifies invariant order.
* [Wide](../../internal/ssac/testdata/fixed/wide.txt) saves offset 256
  in one group while another group saves nil.
* [Pop](../../internal/ssac/testdata/fixed/pop.txt) follows a list
  with independent writer IDs and an extra pause on the nonempty
  path. A stale pop can discard a newer push.
* [Branches](../../internal/ssac/testdata/fixed/branches.txt) checks
  that the post-join write is visible from both scheduling points.
  [Fork](../../internal/ssac/testdata/fixed/fork.txt) merges two
  slice backings and a possibly nil element pointer across a pause.

## Channel scheduling differences

The [channel comparison](../../internal/ssac/testdata/fixed/channels.txt)
uses the existing models and saved plans. It predates the
[typed channel experiment](channels.md). The table gives merged states and steps,
then the number of schedules from a separate exhaustive search.

| Scenario | Model states / steps | Plan states / steps | Model schedules | Plan schedules |
| --- | ---: | ---: | ---: | ---: |
| JobResult | 18 / 32 | 23 / 43 | 39 | 90 |
| QueuedResult | 20 / 33 | 36 / 67 | 39 | 156 |
| Stream | 22 / 34 | 37 / 57 | 122 | 270 |

* After actor 1 enters JobResult, the model has already closed the
  cancellation channel. The plan offers a separate close step. A
  waiter entering next can observe cancellation only in the model.
* After actor 0 enters QueuedResult, the model's select is blocked.
  The plan offers one more step to register on both queues.
* After the Stream consumer enters, the model blocks it immediately.
  The plan offers a step to join the receive queue. If the producer
  enters next, the model offers two transfers and the plan offers one.
  The model can buffer the item or commit a direct handoff. Taking
  the buffered item can drain the slot or refill it atomically from
  the next waiting send.

These differences occur before any state merges. The subsequent
[typed channel experiment](channels.md) follows the model's enabled
actors, variants and successor states at every prefix. Keep the
saved plans separate in performance comparisons until the scheduling
choice is resolved.

## Reproduction

The [360 samples](group-samples.csv) cover 20 rounds per workload
and mode at 73e06cb7 on linux/amd64, Go 1.27.5, AMD Ryzen 9 9950X3D2.
The harness reversed executable order on alternate rounds and ran
fresh processes with warmup and a 100 ms benchmark target. Tests
ran concurrently on other cores. Treat small differences as
exploratory. The subsequent native and channel checks run outside
the benchmarks.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
go test -count=1 -run '^Test(Fixed.*|CompiledChannelSchedules)$' .
go test -count=1 ./internal/ssac ./internal/ssac/testdata/slices
out=$(mktemp -d)
export SCHEDTEST_STUDY_BENCH="$out"
study() {
  taskset -c 0-7 go test -count=1 -timeout 15m -v -run '^TestCompiledBenchmarks$' .
}
SCHEDTEST_STUDY_SLICES=groups study
SCHEDTEST_STUDY_FIXED=1 study
```

Run benchstat on model.txt, region.txt, whole.txt and fixed.txt from
the first directory, then on plan.txt and fixed.txt from the second.
For each paired row, use Python Random(42).choices with replacement
to resample the 20 within-round ratios 10,000 times. Report the 9,500th
sorted median. For profiles use the retained Exchange.fixed.test and
Pop.fixed.test binaries and the [graph profiling procedure](graphs.md#reproduction).

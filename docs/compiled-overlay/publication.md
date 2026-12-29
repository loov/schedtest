# Publishing slices and pointers from compiled actors

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [managed state storage](../architecture.md#managed-state-storage) for the current heap.

The [typed slice experiment](slices.md) now supports replacing a
captured slice or pointer and publishing an array allocated by an actor.
On three two-writer scenarios the typed machines agreed with the
reference search and took 13.85–15.09 µs per search. This extends the
bounded SSA prototype. The experiment used a separate overlay.

This report describes the scalar-array collector. The [pointer
element study](edges.md) extends it to references stored inside arrays.

## Measurements

Medians from the published series. Each sample measures repeated
complete searches after compilation and setup. The model uses Compile,
regions use the existing block overlay, whole uses compiled operations
with general storage, and fixed uses typed snapshots.

| Scenario | Model | Regions | Whole | Fixed | Model → fixed KiB | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Rebind | 72.59 µs | 71.41 µs | 115.50 µs | 13.94 µs | 69.99 → 28.67 | 691 → 27 |
| Publish | 71.76 µs | 71.67 µs | 93.96 µs | 13.85 µs | 52.05 → 17.75 | 523 → 90 |
| Replace | 109.92 µs | 109.20 µs | 139.37 µs | 15.09 µs | 81.86 → 34.29 | 811 → 27 |

Fixed reduced search time by 80.8%, 80.7% and 86.3% relative to the
model (benchstat p < 0.001 for each). Whole increased it by 59.1%,
30.9% and 26.8%. These fixtures have no saved plans, so these numbers
cannot establish parity with schedgen.

All four modes agreed on the counts below. The last column counts
schedules with merging disabled.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Rebind | 75 | 112 | 47 | 80 |
| Publish | 63 | 84 | 33 | 80 |
| Replace | 83 | 132 | 57 | 280 |

## Why collect at scheduling points?

In Replace each actor allocates before it publishes. Keeping arrays in
allocation order separated equivalent states when the writers traded
places. A superseded array could also remain in the state key long after
the last pointer to it died. The first implementation explored **155
states and 208 steps**. The collecting version visits **83 states and
132 steps**. Both pass the independent value checks on all 280 schedules.

A separate comparison alternated the two typed implementations. This
measures the cost of a complete search, including the change in work.

| Scenario | Before | With collection | Steps | Allocated KiB |
| --- | ---: | ---: | ---: | ---: |
| Publish | 14.18 µs | 13.85 µs | 84 → 84 | 16.76 → 17.75 |
| Replace | 25.88 µs | 14.87 µs | 208 → 132 | 66.33 → 34.29 |

Replace took 42.5% less time and allocated 48.3% fewer bytes
(p < 0.001). Publish allocated 5.9% more bytes. Its small timing change
of −2.3% (p = 0.007) merits a repeat before drawing a conclusion.

Separate three-second CPU profiles attributed 5.4% of samples on Publish
and 5.9% on Replace to collection, including callees. Claiming visited
states took 37.9% and 36.4% of samples and accounted directly for 80.9%
and 90.6% of allocated bytes. The Go compiler inlined the forwarding
closure in both cases and reported that the world pointer did not
escape through the collector or the resume function. Larger arrays
can change escape decisions.

## Storage and rollback

[Capture analysis](../../internal/ssac/capture.go) gives a mutable
descriptor a shared field. Every closure referring to that variable
uses the same field. Loading a descriptor takes a copy, so a saved
operand retains its own target after a later assignment. Analysis joins
possible targets and upper bounds across stores. Each pass covers one
more store along a dependency chain. The total number of stores across
the straight-line actors bounds the number of passes.

[Publication analysis](../../internal/ssac/publish.go) traces a stored
value through element addresses, subslices and append destinations.
Each allocation site that can escape gets a shared array and cursor.
Each actor can execute the site once. A growth copies the old elements
into a new slot. Reuse preserves the old slot and offset. A gap after
each slot distinguishes a zero-capacity slice starting at the end of
one slot from a slice starting at the next.

The [collector](../../internal/ssac/collect.go) visits mutable descriptors
in a fixed order, then suspended actors by ID. It copies each live slot
once, rewrites every alias to the new location and clears unused slots.
The collector only needs one pass over roots because the elements are
scalars. It preserves the entire slot, including unused capacity that
a later reslice may expose.

Relocation can affect a suspended peer. The journal ordinarily restores
only the actor that stepped and its shared write set. The emitter puts
movable registers in a shared part and tracks the arrays, cursors and
affected descriptors as whole values. Access masks conservatively
include those fields. This can reduce pruning.

## Checks and limits

The [guarded child builds](../../compiled_machine_test.go) trap plan lookup,
register execution and the SSA evaluator. Independent calculations
walk every schedule prefix for [Rebind](../../internal/ssac/testdata/fixed/rebind.txt),
[Publish](../../internal/ssac/testdata/fixed/publish.txt) and
[Replace](../../internal/ssac/testdata/fixed/replace.txt). They check
old element pointers, writes through aliases and the current shared
values. The tests audit compact rollback and verify partial order,
dynamic order and DPOR against exhaustive search. Separate reference
tests enable SharedMemory and run all three reductions. They limit
exhaustive verification under that instrumentation to smaller graphs.

The [fixtures](../../internal/ssac/testdata/slices/program.go) also
exercise append without growth, a live array pointer, an empty end
view and a subslice retained through a second growth. The emitter
rejects unknown sources such as nil assignment, repeated setup
initializers and oversized or unbounded allocations.

The prototype requires an initialized setup view, scalar elements and
a single straight-line actor group. Each published site allows at most
65,536 data elements across actors, plus one gap per actor. Bounds may
overestimate reachable sizes. Collection works within each site.
Equivalent data allocated at different sites can still produce distinct
keys. Loops, general pointer graphs, maps and a production build path
remain open. The follow-up study covers plain pointer chains that
terminate in scalars.

## Reproduction

The [560 samples](publication-samples.csv) contain 20 rounds per
workload and mode. The initial series uses 3607b6f8 and the published
series uses 9c776b2f. The collection series alternates the saved fixed
binaries from these two runs, reversing version order each round. The
three timed scenarios have identical source across the builds.

Go 1.27.5 on linux/amd64, AMD Ryzen 9 9950X3D2. Each sample uses a
new process, a 100 ms benchmark target and allocation reporting. The
profiles were separate from timing and overlapped other tests. Use
the following commands at the repository root with benchstat on PATH.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
go test -count=1 -run '^TestFixedSlice$' .
go test -count=1 ./internal/ssac ./internal/ssac/testdata/slices
out=$(mktemp -d)
SCHEDTEST_STUDY_SLICES=publish SCHEDTEST_STUDY_BENCH="$out" \
  go test -count=1 -v -timeout 15m -run '^TestCompiledBenchmarks$' .
benchstat "$out"/bench-*/{model,region,whole,fixed}.txt
```

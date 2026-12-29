# Typed snapshots for slices and element pointers

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [the supported Go subset](../model.md#scope) for current slice behavior.

A runtime choice between sharing a backing array and allocating a new
one can fit in a comparable value snapshot. The [SSA experiment](../../internal/ssac/slices.go)
does this when it can bound the size and number of possible arrays.
The [original study](results.md) covers the general runtime and the
comparison with saved plans. These new fixtures have no saved plans.

This report describes the initial implementation. The [publication
study](publication.md) extends it to mutable descriptors and published
arrays, including moving live allocations during rollback searches.

## What survives a step

Each shared array has a world field. Each private array or growing
append has a slot local to its actor. A straight-line actor visits
each allocation site at most once. Two actors at the same site
therefore have different storage. A saved pointer names a slot and
an element offset. A slice adds length and capacity. Resuming rebuilds
native pointers and slices against the current world and local arrays.
No native address becomes part of the state key.

On append, reuse preserves the old slot and offset. Growth copies into
a fresh slot using the model's capacity rule, max(new length, twice the
old capacity). Native Go may choose another capacity. Even after growth
a pointer or subslice can keep the old slot alive. At a yield the frame
keeps only private arrays reachable from live values and clears the rest.
The reduction mask includes potential shared targets and invariant reads.
The mutation journal records individual elements of shared bulk writes.

[Setup views](../../internal/ssac/capture.go) can refer to an element or
a constant subslice, including through another view. An actor can mutate
the elements. Replacing a captured descriptor would invalidate the
static mapping, so the initial emitter rejected it with a source location.

## Correctness checks

The [test harness](../../compiled_machine_test.go) builds a fresh Go overlay
for each [scenario](../../internal/ssac/testdata/slices/program.go). The
test binary traps calls to plan lookup, register execution and the SSA
evaluator and checks that each trap works.

* Grow has two writers. Each chooses whether append stays shared.
  An [independent calculation](../../internal/ssac/testdata/fixed/slices.txt)
  checks shared values and available choices at every prefix of all
  280 schedules. Replaying a transition after exploring its children
  must reproduce the same snapshot.
* Capture starts with a pointer, a subslice and a buffer created by
  setup. Observe exercises a view used only by the invariant and checks
  that an extra write causes a violation.
* Identity reaches a step with two pointers and zero-filled private
  arrays. Only one choice aliases the pointers. The two snapshots
  must compare unequal, and writing through one pointer must affect
  the other exactly when their addresses compare equal.
* Direct and Offset keep element addresses live across steps, including
  offset 256 in a short view. Overlap exercises a runtime length,
  successive appends, a retained pointer, a subslice and overlapping copy.

Grow and Capture agree with the reference search on 75 and 74 states
respectively, each with 120 transitions and 53 paths. Both run compact
rollback audits and compare partial order, dynamic order and DPOR with
exhaustive search under explicit scheduling. SharedMemory inserts extra
scheduling points in the reference model. The regular shared-memory
test runs all three reductions on both workloads and reserves exhaustive
verification for the smaller graphs.

An exploratory exhaustive SharedMemory test timed out after ten
minutes. A separate measurement recorded every transition with
StateGraph, checked for truncation and cycles, and counted paths
from the root by summing successor counts per choice. Each terminal
node contributes one. This reproduces the 280 explicit schedules
for each graph. With SharedMemory the counts rise to 160,466,400
for Grow (3,380 edges) and 141,381,055,200 for Capture (5,102 edges).
Counting paths through merged states assumes the state keys are
correct. It cannot independently verify those keys.

## Search cost

Medians per complete search from the capture series. All four modes
agreed on state, transition and path counts. The model uses ordinary
Compile, regions use the existing block overlay, and whole compiles
the operation sequence with general storage. Fixed uses typed snapshots.

| Scenario | Model | Regions | Whole | Fixed | Model → fixed KiB | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Grow | 92.29 µs | 92.38 µs | 127.42 µs | 16.44 µs | 69.11 → 34.29 | 739 → 27 |
| Capture | 99.96 µs | 97.36 µs | 147.73 µs | 12.61 µs | 74.74 → 38.79 | 739 → 27 |

Fixed reduced search time by 82.2% and 87.4% respectively relative
to the model (benchstat p < 0.001 for each). Whole increased it by
38.1% and 47.8%. These two small searches give no speed estimate
for an unbounded heap or for a single cold invocation.

## Why a smaller frame can allocate more bytes

The first Grow implementation used 102 allocations and 31.72 KiB per
search. Its object profile attributed 84% of allocations to inserting
visited states in traversal.claim. In the default model, runFrames
accounted for 21% of CPU samples and freeze for 19% cumulatively.
advanceWith and Executor.push accounted directly for 66% and 22% of
allocated bytes. Compiling just the operation sequence leaves that
storage work in place.

Two separate comparisons isolate layout changes.

1. Size offsets and IDs from all possible backings, including the
   one-past-end position. Tighten bounds for constant slice limits.
   Median time fell from 17.05 to 16.11 µs (p = 0.004) and allocation
   volume from 31.72 to 18.33 KiB. Allocation count stayed at 102.
2. On growth, the old capacity is strictly less than the requested
   length. That bounds the fresh array more tightly. The amd64 world
   shrank from 136 to 104 bytes. Allocations dropped from 102 to 27,
   but volume rose to 34.29 KiB. The timing difference between 16.06
   and 15.93 µs was inconclusive (p = 0.180).

The [visited table](../../machine.go) uses the world as its map key.
Go 1.27.5 stores keys larger than 128 bytes indirectly. Crossing that
threshold lets the table hold keys inline, eliminating one allocation
per state while increasing the space for spare slots and table growth.
The final Grow profile attributed 91% of allocated bytes and 46% of
cumulative CPU time to traversal.claim. The emitted applySSA accounted
for 4% of CPU samples. Compiler escape analysis reported that its world,
choice and journal arguments did not escape. Measure visited-table
storage alongside frame size in future experiments.

## How much does visited-table growth cost?

The reserve series changes only the initial capacity estimate for the
same typed machines. Setting ExpectedStates to 75 eliminated seven
allocations per search and preserved all counts. Both time differences
had p < 0.001.

| Scenario | Default | With estimate | Allocated KiB | Allocations |
| --- | ---: | ---: | ---: | ---: |
| Grow | 16.73 µs | 12.24 µs | 34.29 → 19.20 | 27 → 20 |
| Capture | 12.63 µs | 9.20 µs | 38.79 → 21.33 | 27 → 20 |

The estimate came from an earlier search. It is unavailable on an
unknown graph, and an overestimate can waste space. The next comparison
should test repeated searches with a prior state count, including
cases where the graph shrinks or grows between runs. This experiment
leaves default sizing unchanged.

## Limits

This is a research path behind ssac.Fixed. It accepts a single
straight-line actor group with scalar elements and statically bounded
storage, including make with dynamic length and constant capacity.
Private sites are limited to 65,536 elements each. The tests use valid
bounds. They do not establish panic and recovery semantics. Later
work covers bounded shared headers and escaping arrays. Loops that
revisit allocation sites, maps and general object graphs still need
other storage and control flow. Neither existing runner can be retired on
this evidence.

## Reproduction

The [480 samples](slice-samples.csv) use the original study's column
order. Each group has 20 rounds per workload and mode. The initial
series used fad7ad3d. Width compares that emitter (wide) with 0b75f720.
Growth compares 0b75f720 (previous) with b166be36. Capture used 8e00e3e4
for both workloads. The reserve series used e7c6a48b. Identity is untimed.

Go 1.27.5 on linux/amd64, AMD Ryzen 9 9950X3D2. The harness warms up
each executable and times repeated complete searches, excluding builds
and setup. Each sample starts a new process with a 100 ms benchmark
target. The executable order reverses each round. The machine was
shared with other work, including a shared-memory verification run
during the capture series and other Go tests during the reserve series.
Compare modes within a series. CPU and allocation profiles came
from separate two-second runs.

Run from the repository root with benchstat available on PATH.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
go test -count=1 -run '^TestFixedSlice$' .
go test -count=1 ./internal/ssac ./internal/ssac/testdata/slices
out=$(mktemp -d)
SCHEDTEST_STUDY_SLICES=1 SCHEDTEST_STUDY_BENCH="$out" \
  go test -count=1 -timeout 15m -v -run '^TestCompiledBenchmarks$' .
benchstat "$out"/bench-*/{model,region,whole,fixed}.txt

reserve=$(mktemp -d)
SCHEDTEST_STUDY_SLICES=reserve SCHEDTEST_STUDY_BENCH="$reserve" \
  go test -count=1 -timeout 15m -v -run '^TestCompiledBenchmarks$' .
benchstat "$reserve"/bench-*/{fixed,reserved}.txt
```

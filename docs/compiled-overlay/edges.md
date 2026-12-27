# Tracing pointer elements in compiled snapshots

An array element can now keep a scalar or another pointer alive across
a scheduling point. The [typed SSA experiment](../../internal/ssac/edges.go)
supports plain pointer chains ending in a scalar, including interior
pointers, nil elements and aliases copied by append and copy. The
ordinary Compile path and both existing runners are unchanged.

## Measurements

Medians per complete search, excluding build time and setup. The model
uses Compile, regions use the existing block overlay, whole compiles
operations with general storage, and fixed uses typed snapshots.

| Scenario | Model | Regions | Whole | Fixed | Model → fixed KiB | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Links | 103.21 µs | 104.35 µs | 132.28 µs | 18.23 µs | 83.27 → 34.29 | 907 → 27 |
| Relay | 115.76 µs | 110.87 µs | 143.03 µs | 19.11 µs | 81.11 → 34.29 | 883 → 27 |
| Deep | 3.940 µs | 3.928 µs | 4.601 µs | 1.430 µs | 5.332 → 3.410 | 42 → 17 |

Fixed reduced search time by 82.3% on Links and 83.5% on Relay relative
to the model (benchstat p < 0.001 for each). Deep is a four-step
correctness case with a single path. These scenarios have no saved
plans, so the results do not establish parity with schedgen.

All four modes agreed on the merged counts. The last column comes
from a separate exhaustive search.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Links | 94 | 148 | 61 | 280 |
| Relay | 89 | 144 | 61 | 280 |
| Deep | 4 | 4 | 1 | 1 |

Separate three-second profiles put the collector at 8.5% of CPU
samples on Links and 11.7% on Relay, including callees. Claiming
visited states accounted for 47.5% and 41.5% respectively and directly
allocated about 91% of bytes in both cases. With Go 1.27.5 and
`-gcflags=-m=2` the compiler reported that the world pointer did
not escape through the collector or the resume function. Larger
arrays may change that result.

## What makes a pointer survive

The [previous implementation](publication.md) traced mutable captures
and suspended actors. It could drop an allocation if its last reference
was inside another allocation. The emitter now stores each pointer
element as a field number and offset. A zero element represents nil.
Field numbers start at one inside arrays so that a pointer to the
first element of field zero remains distinct from nil. A load decodes
the address against the current world. A saved register uses a separate
nil ID outside the range of backing IDs.

[Collection](../../internal/ssac/collect.go) processes sites by
decreasing pointer depth. Every array of `*T` has been compacted before
the collector scans its elements for targets of type `T`. Dead arrays
therefore cannot keep anything else alive. The forwarder preserves the
offset within each live allocation and maps all aliases to one copy.
Scanning the full backing keeps pointers beyond the current slice
length available to a later reslice.

A pointer write can publish a previously local target. The emitter
reserves shared storage for pointer arrays and their possible targets.
An indirect access conservatively includes compatible shared fields.
An allocation cursor is never an application pointer target. Relocation
can change pointer elements that the actor did not touch, so the
journal tracks affected arrays as whole values.

## Correctness checks

The [guarded builds](../../research_ssa_test.go) trap both older
execution paths. Independent calculations walk every prefix of the
560 schedules for [Links](../../internal/ssac/testdata/fixed/links.txt)
and [Relay](../../internal/ssac/testdata/fixed/relay.txt). They give
allocations permanent identities by writer and check observable values
and replay after backtracking. The tests also audit compact rollback
and verify partial order, dynamic order and DPOR against exhaustive
search. The reference model runs all three reductions with SharedMemory,
using exhaustive verification on the smaller cases.

* [Deep](../../internal/ssac/testdata/fixed/deep.txt) clears the last
  link in a two-level chain and checks that both allocations disappear
  immediately.
* [Setup](../../internal/ssac/testdata/fixed/setup.txt) keeps a nil
  pointer across a step, aliases a scalar in field zero and deliberately
  violates a check that reads through an array element.
* [Bulk](../../internal/ssac/testdata/fixed/bulk.txt) reslices to find a
  hidden pointer, copies overlapping ranges, appends an alias and then
  discards the entire row without clearing its elements. A temporary
  build with the depth sort removed failed this test. It retained the
  scalar for one extra transition.

## Limits and next experiment

The collector relies on the type depth decreasing at every link. A
recursive struct can point back to its own type. That case needs a
worklist and forwarding records established before visiting children.
The emitter rejects recursive structs and unbounded pointer arrays
with a source location. The existing straight-line and allocation
bounds still apply. The experiment does not cover arbitrary Go
pointers or invalid dereferences.

The next useful test is a pair of nodes with a shared child and a
cycle. Check identity after rollback, then disconnect the last root
and require the entire cycle to disappear in one transition.

## Reproduction

The [240 samples](edge-samples.csv) came from 91a73cb8 on linux/amd64
with Go 1.27.5 and an AMD Ryzen 9 9950X3D2. The harness launches a
fresh process for each sample, warms up the machine and targets
100 ms per benchmark. It reverses executable order each round for 20
rounds. The subsequent test change in a56e263e affects only untimed
fixtures. Run from the repository root with benchstat on PATH.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
go test -count=1 -run '^TestFixedSliceSSA$' .
go test -count=1 ./internal/ssac ./internal/ssac/testdata/slices
out=$(mktemp -d)
SCHEDTEST_STUDY_SLICES=edges SCHEDTEST_STUDY_BENCH="$out" \
  go test -count=1 -timeout 15m -v -run '^TestStudyBenchmarks$' .
benchstat "$out"/bench-*/{model,region,whole,fixed}.txt
```

# Cycles in typed SSA snapshots

> [Historical compiler study](../compiled-overlay.md#research-archive).
> The current compiler also handles [managed state](../architecture.md#managed-state-storage).

A compiled actor can now allocate linked structures, publish a head
pointer and resume with a reference to an older version of the list.
At this stage the [fixed emitter](../../internal/ssac/fixed.go) ran only
in the research overlay.

## Measurements

Median time per complete search on Oak. The model uses Compile,
regions use the existing block overlay, whole compiles operations
with general storage, and fixed uses typed snapshots. Build and setup
time are excluded.

| Scenario | Model | Regions | Whole | Fixed | Model → fixed bytes | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Recursive | 106.17 µs | 106.25 µs | 137.68 µs | 20.06 µs | 85,268 → 29,870 | 907 → 27 |
| Push | 157.38 µs | 153.72 µs | 195.23 µs | 30.96 µs | 113,972 → 51,727 | 1,219 → 29 |
| Mutual | 13.788 µs | 13.670 µs | 16.097 µs | 4.532 µs | 5,108 → 8,620 | 67 → 23 |

Fixed reduced search time by 81.1%, 80.3% and 67.1% respectively
relative to the model (benchstat p < 0.001 for each). None of these
scenarios has a saved plan to compare against schedgen.

In separate CPU profiles, collection including callees accounted for
8.0% of samples on Recursive and 8.2% on Push. Recording visited states
in claim accounted for 53.5% and 55.4% respectively. The same function
directly allocated 88.9% and 93.9% of sampled bytes. Go escape analysis
reported that the world pointer did not escape through collection or
resume in either build.

**Mutual allocated 69% more bytes despite fewer allocations.** The
model tracks state IDs. The fixed search uses an 80-byte world as a
map key. The allocation profile attributed 63% of its bytes to claim.
In a separate experiment, setting ExpectedStates to the observed 15
states reduced the fixed cost to 6,284 bytes and 20 allocations per
search. Even with that information it still allocated more than the
model. This difference matters for small searches.

## Collection

The [array collector](edges.md) runs first. An array can point into a
node, and a node can contain scalar fields and pointers to other nodes.
Restricting fields this way rules out a link back into an array that
has already moved.

The [node collector](../../internal/ssac/graphs.go) starts from direct
roots, surviving pointer arrays and live registers of suspended actors.
A zeroed root cell represents nil. A saved register uses a different
encoding where zero can name the first allocation. When that field
can move, the actor's program counter determines whether the register
is live.

Each allocation site has one slot per actor. On first reaching a node,
copy it into the next slot at its site, record the forwarding offset
and enqueue the copy. A second reference reuses that offset. Scanning
the queued copies rewrites each child pointer, including links back to
an ancestor. The queue holds at most one entry per site per actor.
Unreachable cycles disappear on the same transition that drops the
last root. The journal tracks the roots, node arrays and allocation
counts so backtracking restores their previous addresses together.

## Checks

All four timed modes agreed on the first three rows. The last two
cases exercise specific collector behavior without timing it. The
[reference tests](../../internal/ssac/testdata/slices/graphs_test.go)
run the default and interpreted configurations. ModelCompare checks
optimized state against a full copy at every prefix. A separate
[native run](../../internal/ssac/testdata/slices/traces_test.go)
compares all 582 complete schedules with the fixed overlay, including
actor IDs, labels and variants. The guarded builds
trap both old execution paths, audit compact rollback and verify
partial order, dynamic order and DPOR against exhaustive search.
The model also runs all three reductions with SharedMemory and
verifies the smaller cases exhaustively.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Recursive | 94 | 148 | 61 | 280 |
| Push | 151 | 200 | 73 | 280 |
| Mutual | 15 | 24 | 10 | 20 |
| Diamond | 4 | 4 | 1 | 1 |
| Drop | 3 | 3 | 1 | 1 |

* [Recursive](../../internal/ssac/testdata/fixed/recursive.txt) checks
  self-cycles while writers replace each other's roots. [Push](../../internal/ssac/testdata/fixed/push.txt)
  checks a linked list with stale head updates. Both walk every schedule
  prefix using permanent writer IDs to predict the reachable graph.
* [Mutual](../../internal/ssac/testdata/fixed/mutual.txt) links two
  different types, one generic, with no setup roots. A temporary build
  that scanned inactive registers reached 21 states instead of 15.
* [Diamond](../../internal/ssac/testdata/fixed/diamond.txt) links two
  parents in a cycle with a shared child. Only a suspended register
  keeps the graph alive after clearing the slice element. Temporary
  builds that skipped the child links in Diamond or the predecessor
  link in Push failed their independent graph checks.
* [Drop](../../internal/ssac/testdata/fixed/drop.txt) publishes a cycle,
  clears the head, checks that storage is empty and reads nil on resume.

## Limits

This study used straight-line actors with bounded allocations.
It accepts individual named structs with supported scalar fields and
pointers to other supported nodes. Arrays can hold node pointers.
Inline node arrays, maps in nodes, pointers from nodes to scalar
storage and field addresses saved or published across steps need
additional representation. Unsupported shapes get a source diagnostic.
Invalid dereferences remain outside this study.

The [actor group study](groups.md) adds a conditional list pop with a
nil check, a pause on just one path and a second group that can push
while the pop is suspended.

## Reproduction

The [240 samples](graph-samples.csv) came from a713a6bd on linux/amd64
with Go 1.27.5 and an AMD Ryzen 9 9950X3D2. Each of 20 rounds ran
fresh processes with a warmup and a 100 ms benchmark target. The
harness reversed executable order on alternate rounds. Part of the
scheduler crosscheck overlapped the builds and early sampling.
Treat small timing differences as exploratory.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
go test -count=1 -run '^TestFixedSlice$' .
go test -count=1 ./internal/ssac ./internal/ssac/testdata/slices
out=$(mktemp -d)
SCHEDTEST_STUDY_SLICES=graphs SCHEDTEST_STUDY_BENCH="$out" \
  go test -count=1 -timeout 15m -v -run '^TestCompiledBenchmarks$' .
benchstat "$out"/bench-*/{model,region,whole,fixed}.txt
```

For profiles, run the retained Recursive.fixed.test and Push.fixed.test
binaries from internal/ssac/testdata/slices with -test.run=^$,
-test.bench=^BenchmarkStudy, -test.benchtime=3s and separate
-test.cpuprofile and -test.memprofile files. Use go tool pprof with
-top -cum for CPU and -sample_index=alloc_space for bytes. For the
Mutual allocation check, set expectedStates to 15 for Mutual in the
fixed benchmark and compare ten runs of 1,000 searches each.

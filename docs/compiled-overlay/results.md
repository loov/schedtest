# Measurements for one compiled SSA backend

> [Historical compiler measurements](../compiled-overlay.md#research-archive).
> See the [retirement report](retirement.md) for the final timings and
> [the benchmark guide](../performance.md#speed-and-memory) for current commands.

These experiments compare prototypes against the interpreter and
saved plans available at the measured revisions. In these tables,
“default” means the default at that revision. Some harness settings,
such as `SCHEDTEST_STUDY_FIXED`, apply only to the older code.

SSA produced code as fast as a saved plan on several bounded
scenarios. On the seven scenarios in the
original general storage experiment, compiling the operation sequence increased
median search time by 26% to 91%. The [managed frame compiler](#managed-frame-coverage)
uses different code generation. Its [early warm searches](#managed-searches-after-visited-storage-changes)
matched the default model's allocation counts and bytes. At that stage
managed Transfer took about 1% longer. SparseHeapWarm met the timing targets.
The [fixed row buffer](#reusing-visited-storage) takes about a fifth
of the default model time on repeated searches. The copy layout
keeps 374,360 bytes of visited storage between calls.

The [plan](../compiled-overlay.md) sets separate gates for a useful
experiment and for deletion. The evidence supports deriving typed
snapshots from SSA where possible and retaining a general heap for the
rest. These experiments alone cannot establish coverage of arbitrary Go programs.

The [slice follow-up](slices.md) extends typed snapshots to bounded
appends, aliases and views captured in setup. It adds two search
comparisons and measures the cost of changing the visited map key size.

The [publication study](publication.md) adds mutable slice and pointer
captures and a collector for bounded arrays. It measures the extra
states that dead allocations and allocation order can create.

The [pointer element study](edges.md) follows aliases through arrays
and slices. It checks reclamation when a discarded array still holds
the last pointer to an allocation.

The [graph study](graphs.md) adds recursive structs and initially nil
roots. It checks aliasing through cycles and measures how much of a
search goes to copying live nodes and recording visited states.

The [actor group study](groups.md) adds distinct continuations,
conditional suspension and ordered checks. It compares 8,325 complete
schedules with native goroutines and locates the first scheduling
differences in the channel examples.

The [channel study](channels.md) runs those examples with typed
snapshots. The compiled search agrees with both model modes on all
467 schedules across ten scenarios and replays an invariant failure
in both directions. The three example searches took 66–78% less time
than the default model. Their saved plans still explore different graphs.

The [mutex study](mutexes.md) compares 868 schedules with both model
modes. Two of the scenarios also match generated plans on every
transition. Both meet the proposed timing target with copied and
compact storage. Copying Reset costs 19% more bytes than its plan.

The [atomic study](atomics.md) compares a two-actor counter with a
generated plan. Both explore the same 48 transitions. The SSA search
took 6.34% less time with copied snapshots and 7.86% less with compact
snapshots.

The [wait group study](waitgroups.md) checks two workers retrying a
compare-and-swap. Both machines find the lost update when a worker
skips its retry and replay each other's schedules.

The [loop study](control.md) runs six 2,048-iteration workloads with
typed snapshots. Search time fell 53–97% from the region overlay.
The study also checks state merges across pauses in loops and the
identity of escaping scalar panics.

The [method study](methods.md) moves two scheduling points into a
method on a shared struct. All 99 transitions still match CountPlan.
The paired median time ratios were 0.981 for copy and 0.923 for compact.

The [setup study](setup.md) checks closure bindings across loop trips.
Sharing an actor body when all captures agree cut copied search time
by 8.97% on LoopCounter.

The [call study](calls.md) adds branches and loops in helpers,
multiple results, local closures and bounded recursion. Reusing saved
scalar fields cut recursive search time by 11.49%. That search still
allocates 2.76 times the bytes of the default model.

## What ran

* [Fixed storage](../../internal/ssac/fixed.go) emits a value machine
  from static actor groups. It saves live scalar locals across
  steps, supports shared scalars and fixed arrays, and emits the
  invariant and journal accesses. Unsupported shapes fail at emission.
  In the directive-free fixture the test binary traps plan lookup,
  register dispatch and the SSA evaluator. It calls each trap first.
  The test restores two different saved values at one continuation,
  checks full and compact searches, minimizes the lost update to six
  steps and replays it.
* [General storage](../../compiled_workflows_test.go) prebinds typed
  operations and emits straight-line Go in groups of up to eight, with
  entry labels, instruction charging and the existing unwind path. The
  old dispatch loop, instruction switch and value switch trap. This
  prototype extracts operation bodies from the existing runtime. It
  still binds SSA descriptors and uses runtime operand, call and branch
  helpers. It proves an alternative execution path, but still depends
  on interpreter source and metadata. It cannot ship independently.
* Regions (revision `b884ccc1`) are the existing hybrid overlay.
  They still return to dispatch. The branch extends them with
  width-correct arithmetic and checked pointer-to-array indexing.
  The R4 key includes instruction count, array length and stride.
  Old registrations cannot match. Saved plans and the default runner
  remain available. Run opts into fixed storage for a selected test.
  The general emitter still requires the research harness.

A monolithic general emitter expanded to about 68 MB of source and
the Go compiler reached about 55 GiB of resident memory before the
trial was stopped. Sharing small chunks let the same corpus build.
The reference prepass found 1,351 distinct sequences containing
222,234 operations. The second build used 3,834 distinct chunks.

## Execution and storage

Median time per complete warm search on Oak. Each PageHits cell
visited 1,120 states and 2,804 steps on 1,688 paths.

| PageHits | Model snapshots | Typed snapshots |
| --- | ---: | ---: |
| Register dispatch with regions | 1,562 µs | 507 µs |
| General compiled bodies | 1,965 µs | — |
| Direct typed Go | — | 207 µs |
| Saved plan | — | 207 µs |

The dispatch adapter (revision `b884ccc1`) copies live
values between a typed world and the original actor frame and runs the
typed check. It compares every reachable successor against direct Go.
The walk includes the initial world as a 1,121st value. Conversion and
dispatch together cost about 300 µs above direct code and 5,608 extra
allocations per search. The model-snapshot column includes its original
invariant execution. The two compiled cells use different lowerings,
so the matrix does not isolate a pure storage multiplier.

| Paired search | Steps | Plan µs | Fixed µs | Paired median fixed / plan | Upper 95% | Fixed bytes / allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| PageHits | 2,804 | 206.9 | 206.6 | 0.999 | 1.027 | 396,658 / 39 |
| Latency, full copy | 2,994 | 15,864 | 15,656 | 0.977 | 1.005 | 41,732,542 / 1,053 |
| Latency, compact | 2,994 | 449.9 | 445.8 | 0.991 | 1.005 | 299,905 / 104 |

These are the matrix series. For each of 20 rounds divide the fixed
time by its paired plan time. Resample those ratios with replacement
20 at a time, take 10,000 medians and report the 9,500th sorted value
(Python Random seed 42 per row). Both best settings meet the proposed
1.05 upper bound in this series. The earlier rollback series gave
PageHits a point ratio of 1.002 and upper bound of 1.011. A strict win
on every run remains unproven.

The first compact Latency prototype took 110,259 µs. An unknown write
set forced the journal to inspect 4,097 array entries even on steps
without a store. Deriving access masks at the same sites as emitted
loads and stores brought the median down to 445 µs. The regression
checks all four access masks and compares rollback with full copies
under Audit over 1,014 states and 2,994 transitions.

## General storage

The baseline series holds transition caching and search options
constant. Each timing is in µs per complete search. The last three
columns describe the general compiled prototype. Retained bytes are
the model's StorageBytes divided by states after one smoke search.
This includes fixed costs and excludes unreported process memory.
The fixed machine supplies no equivalent counter.

| Workload | States / steps | Default | Regions | General | ns / step | Allocs / step | Retained B / state |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| PageHits | 1120 / 2804 | 1557 | 1562 | 1965 | 701 | 6.01 | 49.9 |
| Latency | 1014 / 2994 | 1902 | 1927 | 2900 | 969 | 6.01 | 46.5 |
| JobResult | 18 / 32 | 22.43 | 22.44 | 28.60 | 894 | 8.56 | 362.3 |
| Stream | 22 / 34 | 24.71 | 24.17 | 32.89 | 967 | 10.12 | 598.0 |
| Row buffer | 1387 / 4332 | 2545 | 2826 | 4870 | 1124 | 2.00 | 45.6 |
| Transfer | 25 / 37 | 19.11 | 19.53 | 25.67 | 694 | 2.51 | 383.7 |
| Sparse heap | 6 / 6 | 7.27 | 7.15 | 12.27 | 2045 | 7.50 | 1552.8 |

The general prototype took 9.95 times the saved PageHits time and
6.51 times the compact Latency time in the baseline series. It added
55 allocations per JobResult search, 106 per Stream search and 14 per
sparse heap search. The row buffer already ran 11% slower with the
original regions. Its many short regions end in array addressing and
synchronization. More compiled instructions alone do not predict a win.

The other saved plans explored different graphs. JobResult took
5.37 µs for 23 states and 43 steps, Stream 14.40 µs for 37 and 57,
and Transfer in the row buffer 276.6 µs for 775 and 2,350. Stream
uses queued delivery. The row buffer uses method plans and an ordinary
SSA setup with two readers and two writers. The timed search omits the
extra test-installed observers. The
[channel comparison](groups.md#channel-scheduling-differences)
locates the first differences in close, queue registration and
handoff. These three timings cannot count toward parity. Neither
cancellation in Interruptible nor a port of its custom terminal
checks is covered by this comparison.

### Warm searches with managed frames

The [modeltest benchmarks](../../internal/modeltest/model_test.go) use
a queue handoff and a sparse heap with live interior pointers. At
`a6dfd268`, both guarded searches still take longer than the default
model. Each search must repeat the complete warmup result. The table
gives medians in µs per search. The last column gives the paired median
of compiled time divided by model time and its one-sided 95% upper bound.

| Workload | States / steps / paths | Default | Compiled before | Compiled after | After / default |
| --- | ---: | ---: | ---: | ---: | ---: |
| Transfer | 25 / 37 / 14 | 18.99 | 23.48 | 23.35 | 1.212 / 1.234 |
| SparseHeapWarm | 6 / 6 / 1 | 6.941 | 10.680 | 9.853 | 1.421 / 1.432 |

In the sparse heap, managed indexing asked Go for struct field
offsets just to find out whether elements occupied any space.
The allocation profile attributed 4.23 million allocations over
300,000 searches to `go/types` computing offsets through
`frameOps.IndexAddr`. Checking for zero size directly removed those
allocations. The [stride test](../../model_fast_test.go) compares
against Go sizes and requires zero allocations. Benchstat measured
a 7.74% time reduction for SparseHeapWarm (p < 0.001). The Transfer
difference was inconclusive (p = 0.159).

| Workload | Allocations before / after / default | Bytes before / after / default | Retained bytes after warmup, all three |
| --- | ---: | ---: | ---: |
| Transfer | 93 / 93 / 93 | 6,388 / 6,388 / 6,068 | 9,592 |
| SparseHeapWarm | 45 / 31 / 31 | 4,628 / 4,404 / 4,084 | 9,317 |

Retained bytes are the machine's `StorageBytes` estimate. At `a6dfd268`
the extra 320 bytes per search came from two escaping machine copies.
Compiler diagnostics with `-gcflags='github.com/loov/schedtest=-m=2'`
show both the receiver and `original` escaping in
[Explore](../../machine.go). The default machine occupies 416 bytes.
The compiled build includes [execution metadata](../../boundary_child.go),
bringing it to 536 bytes. The allocator charges 576 bytes instead of
416 per copy on this platform. After the stride change,
`Executor.eval` had the most self time under `Explore` in the sparse
heap CPU profile.

The [120 samples](dynamic-search.csv) use Go 1.27.5 on linux/amd64,
AMD Ryzen 9 9950X3D2. Build the default model and the guarded binary
at `a6dfd268`. Build the earlier guarded binary at `8bb262a7`. Keep
each binary outside its checkout.

```sh
out=$(mktemp -d)
go test -c -o "$out/model.test" ./internal/modeltest
SCHEDTEST_STUDY_PACKAGE=1 SCHEDTEST_STUDY_PACKAGE_BINARY="$out/compiled.test" \
  go test -timeout 20m -count=1 -run '^TestCompiledFixedPackage$' .
```

From internal/modeltest, set GOMAXPROCS=8 and GOMEMLIMIT=4GiB.
Run each binary on CPUs 0–7 with `-test.run='^$'`,
`-test.bench='^Benchmark(Transfer|SparseHeapWarm)$'`,
`-test.benchmem` and `-test.benchtime=100ms`. Warm up once, then
run 20 rounds in model, before, after order. Reverse the order on
even rounds. Use the [paired bootstrap](mutexes.md#reproduction).
These measurements exclude package loading, binding and the first
search. Collect CPU and allocation profiles separately with a single
benchmark and `-test.benchtime=300000x`.

### Managed searches after binding operands

The [280 samples](managed-warm.csv) repeat the two modeltest searches.
Transfer here is the queue handoff with 25 states, 37 steps and 14
paths. SparseHeapWarm has six states, six steps and one path. All seven
builds gave the same counts. Times are medians in µs per complete
search. The last column compares the guarded build with the default
model at the same revision, using the paired median and one-sided
95% upper bound.

| Workload | Previous guarded | Current default | Current guarded | Guarded / default |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 23.53 | 17.71 | 21.03 | 1.187 / 1.203 |
| SparseHeapWarm | 9.888 | 6.763 | 8.192 | 1.207 / 1.218 |

Benchstat measured reductions of 10.61% and 17.15% respectively in
guarded median time. The default model also improved by 7.32% and
3.00%. All four changes have p < 0.001. Both guarded searches still
miss the [retirement targets](implementation.md#performance-and-build-cost).

The [machine](../../machine.go) now holds a pointer to the optional
typed search metadata in the compiled child. Rebinding a copy leaves
the original intact. Both builds allocate each escaping machine copy
in the 416-byte size class. That removes 320 bytes per guarded search.

The [timer iterator](../../model_schedule.go) used to capture the
choice and clock locals on every actor step. Keeping it on the clock
path saves two allocations and 64 bytes per ordinary step in both
builds. [TestResumeAllocations](../../model_snapshot_test.go) checks
that repeating a warmed actor step allocates nothing.

Packing two flags beside the initial state also shrank the default
traversal to 1,016 bytes.
The compiled traversal still occupied 1,024 bytes before the heap
header. That put the two traversals in different allocation classes.
Keeping [compact observers](../../compact.go) local to the journal
walk brings them to 984 and 992 bytes respectively, both in the
1,024-byte class. The [size check](../../boundary_execution_test.go)
reserves space for the heap header.

| Workload | Allocations before / now | Bytes before / now | Retained bytes after warmup |
| --- | ---: | ---: | ---: |
| Transfer | 93 / 19 | 6,388 / 3,572 | 9,592 |
| SparseHeapWarm | 31 / 19 | 4,404 / 3,572 | 9,317 |

The table starts with the earlier guarded binary. Both current builds
give the same allocation counts and bytes. Retained bytes use the
machine's estimate in all seven builds. The [allocation study](#do-transitions-allocate)
measures a different cost. All 21 fixed machines and the inline and
explicit variants of 40 frame fixtures still allocated zero objects
per pass on amd64 at `5fe83d0e`.

The [frame binder](../../model_fast.go) resolves common register
operands and literals once. It also computes the stride and fixed array
length for indexing. Slice lengths and live register values still come
from the current frame. Oversized elements stay on the general path.
An unreachable access must not fail compilation, and a nil array
pointer must panic before the runtime tries to compute the stride.

Binding operands reduced the SparseHeapWarm median by 6.69%.
Transfer was inconclusive (p = 0.857). The next build, which binds
index layouts and tracks reader exits, cut a further 10.88% from
SparseHeapWarm and 4.41% from Transfer. Moving compact observers
saved 128 bytes per guarded search, with a 1.66% increase in the
SparseHeapWarm median and an inconclusive change for Transfer
(p = 0.620). The other differences have p < 0.001.

Separate CPU profiles of 300,000 searches at `4766182f` put more of
the difference in executing frames than in saving states. Under
`Explore`, cumulative time in `Executor.run` was 2.40 s guarded and
1.59 s default for Transfer, 0.98 s and 0.58 s for SparseHeapWarm.
The corresponding times in `image.freeze` were 2.02 s and 1.77 s,
then 0.88 s and 0.81 s. For Transfer, `Executor.call` accounted for
0.80 s guarded and 0.14 s default. The default model bypasses this
function for some calls. Compare all call paths together when
testing direct bindings.

Use the [same build commands and benchmark settings](#warm-searches-with-managed-frames)
as above. Run each binary from the internal/modeltest directory of its
original build. Run the seven binaries in the listed order and reverse the
order on even rounds. The CSV names identify the builds.

| CSV name | Revision | Build |
| --- | --- | --- |
| model | `1a0c0cb5` | Default |
| before | `1a0c0cb5` | Guarded |
| control | `1967b50f` | Guarded with smaller copies and timer change |
| after | `fff44435` | Guarded with bound operands |
| layout | `5fe83d0e` | Guarded with bound index layouts and reader exit tracking |
| default | `4766182f` | Default |
| guard | `4766182f` | Guarded with local compact observers |

### Managed calls and branches

The [frame binder](../../model_fast.go) now recognizes calls with up
to two arguments, including direct calls and model operations. Calls
that need a dynamic callee or a string to be interned still evaluate
their arguments at the call site. A bound call reads live registers
each time it resumes. Loop branches stage the incoming register values
before assigning any of them, so a back edge can swap two values.
The default model and managed frames use the same rules for direct
integer operations.

The [entry check](../../boundary_blocks.go) charges each instruction
before running it. Shared-memory builds still check whether each access
can suspend. The [boundary test](../../internal/ssac/testdata/boundary/frames_test.go)
compares the two binaries at every instruction limit from one through
the first successful search, including recovery from a nil access.

Times are medians in µs per operation. The last column gives the
paired median time ratio and its one-sided 95% upper bound. The
previous and new guarded builds trap both legacy runners. The default
column uses the same revision as the new guarded build.

| Workload | Previous guarded | Default | New guarded | Guarded / default |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 20.58 | 17.69 | 18.59 | 1.053 / 1.055 |
| SparseHeapWarm | 7.960 | 6.839 | 7.242 | 1.057 / 1.069 |
| SparseHeap | 307.1 | 81.76 | 84.59 | 1.035 / 1.041 |
| CompileSentinel | 339.8 | 119.0 | 123.3 | 1.021 / 1.070 |

All six binaries explored the same warm graphs. Transfer visited 25
states in 37 steps over 14 paths. SparseHeapWarm visited six states
in six steps over one path. Each search took 19 allocations and
3,572 bytes. The machines still reported 9,592 and 9,317 retained
bytes respectively. This estimate excludes the package index.

Benchstat measured median time reductions of 9.68% for Transfer and
9.03% for SparseHeapWarm from the previous guarded build. Both still
miss the [retirement targets](implementation.md#performance-and-build-cost).
The intermediate builds help locate the changes.

| Change from previous row's build | Transfer | SparseHeapWarm |
| --- | ---: | ---: |
| Bind calls and returns | −3.92% | Inconclusive (p = 0.836) |
| Bind branches and integer operations | −3.23% | −8.09% |
| Inline instruction check | −2.69% | −3.53% |
| Index setups | Inconclusive (p = 0.251) | +2.64% |

The other timing differences in this breakdown have p < 0.001.
The inline check added 1.99 MB to the guarded package binary,
bringing it to 281.42 MB. The index lookup happens outside the
warm search loop. The samples show a slowdown on SparseHeapWarm
in that build, but do not establish its cause.

Separate CPU profiles under `Explore` give the following cumulative
seconds for 300,000 warm searches. The execution gap shrank in both
workloads. Check state capture next, particularly `image.seal`, which
accounted for 1.25 s of Transfer and 0.83 s of SparseHeapWarm in the
new guarded build. Within that time, saving suspended frames took
0.98 s guarded and 0.73 s default for Transfer. Committing heap pages
took 0.23 s and 0.22 s. In SparseHeapWarm collection took 0.42 s and
0.35 s. Repeat the profiles before attributing the difference to
either operation. The allocation profiles still put the sampled
objects in search bookkeeping.

| Workload and function | Previous guarded | Default | New guarded |
| --- | ---: | ---: | ---: |
| Transfer, `Executor.run` | 2.45 | 1.89 | 1.94 |
| Transfer, `image.freeze` | 1.87 | 1.67 | 1.83 |
| SparseHeapWarm, `Executor.run` | 1.00 | 0.73 | 0.66 |
| SparseHeapWarm, `image.freeze` | 0.79 | 0.87 | 0.97 |

Fresh machines also pay for locating a setup. In a separate profile of
10,000 SparseHeap iterations, the previous guarded binary spent
2.18 s of CPU time in `visitScenarios`. Each call to Compile looked
through all the package's named scenarios and nested literals.
[Package loading](../../model_compile.go) now records each setup by
physical file and byte offset once, before publishing the package.
An edited package resolves its own functions. The new guarded profile
had no samples in `visitScenarios` for the same iteration count.

SparseHeap creates a fresh machine and runs its first search on every
iteration. CompileSentinel compiles a setup that reads package globals.
Both reuse a loaded package. Neither measures a cold Go build or child
startup. Relative to the build immediately before indexing, their
medians fell by 72.06% and 62.88% (both p < 0.001). The new guarded
build still takes 3.45% longer than the default on SparseHeap.
CompileSentinel was inconclusive against the default (p = 0.091).

| Fresh operation | Default allocations / bytes | Guarded allocations / bytes |
| --- | ---: | ---: |
| SparseHeap | 477 / 138,905 | 489 / 138,857 |
| CompileSentinel | 220 / 54,955 | 224 / 54,964 |

The [480 samples](calls-bound.csv) use the [same build commands and
benchmark settings](#warm-searches-with-managed-frames) with
`-test.bench='^Benchmark(Transfer|SparseHeapWarm|SparseHeap|CompileSentinel)$'`.
Run the binaries in table order and reverse the order on even rounds.

| CSV name | Revision | Build |
| --- | --- | --- |
| before | `3a9523dd` | Previous guarded |
| calls | `e1654052` | Guarded with bound calls and returns |
| ops | `fbabea1a` | Guarded with bound branches and integer operations |
| guard | `f019286e` | Guarded with an inline instruction check |
| indexmodel | `4958e5ad` | Default |
| index | `4958e5ad` | Guarded with indexed setups |

### Saving suspended frames and binding literals

The [snapshot code](../../model_state.go) now uses ID zero for
empty stacks, defer lists and live register files. Empty components
of a continuation cannot be distinguished by Go code. A nil slice
and an allocated empty slice still have different representations.
The [register saver](../../model_live.go) now checks the first
snapshot even when fewer than six registers are live. If all live
words match, the continuation can reuse that ID without interning
the tuple again.

The [frame binder](../../model_fast.go) resolves one-word loads and
stores and array prefixes, including the backing array of a slice
made with constant capacity. The runtime still checks for a nil base
and uses the original panic handling for out-of-range lengths.
The runtime interns a literal label when the call executes. On
resumption, the current frame supplies the actor and choice count.
Named choices use the length of the evaluated slice.

Transfer visited 25 states in 37 steps over 14 paths. SparseHeapWarm
visited six states in six steps over one path. Every warm sample
reported 19 allocations and 3,572 bytes per search. The machines
reported 9,592 and 9,317 retained bytes respectively. Times are
medians in µs. The last column gives the paired median ratio and
one-sided 95% upper bound against the default at the same revision.

| Workload | Previous guarded | Default | New guarded | Guarded / default |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 18.74 | 17.07 | 17.43 | 1.023 / 1.026 |
| SparseHeapWarm | 7.210 | 6.881 | 6.615 | 0.966 / 0.970 |
| SparseHeap | 85.08 | 82.08 | 83.70 | 1.020 / 1.032 |
| CompileSentinel | 121.2 | 126.2 | 121.4 | 0.962 / 0.998 |

Benchstat measured a 7.01% reduction for guarded Transfer and 8.25%
for guarded SparseHeapWarm. The default model gained 4.21% on Transfer
from the shared changes. Its SparseHeapWarm result was inconclusive
(p = 0.846). The guarded median was 2.08% slower than the current
default on Transfer and 3.87% faster on SparseHeapWarm. All four warm
comparisons with the previous or current guarded build have p < 0.001.
CompileSentinel was inconclusive against the default (p = 0.134).

The individual changes to the guarded build gave the following
median differences against the preceding guarded binary.
Differences without an explicit p-value have p < 0.001.

| Change | Transfer | SparseHeapWarm |
| --- | ---: | ---: |
| Avoid redundant snapshot lookups | −3.62% | Inconclusive (p = 0.482) |
| Bind word accesses and array prefixes | −1.78% | −5.59% |
| Bind labeled steps | −1.90% | −0.56% (p = 0.008) |
| Reuse literal slots | Inconclusive (p = 0.794) | −1.85% (p = 0.001) |

A separate instrumented build at `88cbd744` compared both runners
through setup, warmup and one search of each benchmark. For each
saved frame the trace recorded its source position, program counter,
stack base, local count, live slots, restored register values and
defers. It also recorded each saved thread's gate, stack, variant
count and started flag, heap sizes and object counts before and after
collection, and every heap store's address and old and new words.
The ordered traces matched exactly. These builds were excluded
from timing and allocation measurements.

| Workload | Seals | Saved threads | Saved frames | Heap stores | Changed words |
| --- | ---: | ---: | ---: | ---: | ---: |
| Transfer | 75 | 56 | 80 | 111 | 105 |
| SparseHeapWarm | 13 | 11 | 11 | 58 | 56 |

Each seal contributed two trace events. The last column counts stores
that changed the word, including repeated writes to one address.

For 300,000 Transfer searches, the CPU profiles under `Explore`
showed 1.07 s in `program.save` before and 0.76 s after, compared
with 0.81 s in the current default. For SparseHeapWarm the time in
`image.collect` was 0.35 s before and 0.38 s after, compared with
0.35 s in the default. These samples do not point to excess
collection as the cause of the earlier slowdown.

Binding more operands grew the literal table. Searching its first
eight entries before appending a word keeps binding linear even
with many distinct constants. SparseHeap dropped from 491 allocations
and 139,113 bytes per fresh machine and search to 489 and 138,729.
The default used 477 and 138,905. For CompileSentinel, the guarded
build used 223 allocations and 54,932 bytes. The default used 220
allocations and 54,955 bytes.

A separate allocation profile of 5,000 fresh SparseHeap iterations
at `88cbd744` with `-test.memprofilerate=16384` attributed about 15
objects per machine to generated block closures. Each binds up to
four instructions. The default allocates its own register code.
The difference in total allocations is smaller than the number of
block closures. Reusing the closures across machines would retain
the wrong instructions or operand tables.

Use the [same four benchmarks and paired procedure](#managed-calls-and-branches)
for the [560 samples](frame-costs.csv). Run the binaries in table order
and reverse the order on even rounds.

| CSV name | Revision | Build |
| --- | --- | --- |
| model | `2f0331c0` | Previous default |
| before | `2f0331c0` | Previous guarded |
| saved | `9c4c459e` | Guarded with fewer snapshot lookups |
| access | `6d0e782c` | Guarded with word accesses and array prefixes |
| guard | `88cbd744` | Guarded with labeled calls |
| newmodel | `b93282c6` | Default |
| reuse | `b93282c6` | Guarded with shared literal slots |

### Managed block dispatch

[Dispatch](../../model_compiled.go) divides the instruction index by
four to select a block and uses the remainder to resume within it.
Using an unsigned local removes the signed corrections from the
amd64 assembly. The split uses a shift and a mask. Benchstat found
no significant change from the preceding guarded binary on any of
the four benchmarks (p ≥ 0.211).

The [320 samples](frame-dispatch.csv) repeat the [preceding
procedure](#saving-suspended-frames-and-binding-literals) in a
separate series. Run `before` (guarded at `2f0331c0`), `reuse`
(guarded at `b93282c6`), `splitmodel` (default at `0f085e65`) and
`split` (guarded at `0f085e65`) in that order. Reverse it on even
rounds. Times are medians in µs. The ratio and one-sided upper 95%
bound use paired samples from `split` and `splitmodel`.

| Workload | Previous guarded | Default | New guarded | Guarded / default |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 18.81 | 17.12 | 17.40 | 1.015 / 1.021 |
| SparseHeapWarm | 7.202 | 6.626 | 6.660 | 1.004 / 1.011 |
| SparseHeap | 84.87 | 81.97 | 83.12 | 1.015 / 1.026 |
| CompileSentinel | 120.3 | 121.6 | 122.6 | 1.009 / 1.051 |

Both warm guarded medians fell by 7.52% against `before` (p < 0.001).
Against the current default, Transfer took 1.59% longer (p < 0.001).
The earlier lead on SparseHeapWarm did not repeat (p = 0.274).
The warm searches still agree on graph sizes, retained bytes, and
19 allocations totaling 3,572 bytes per search. Both upper bounds
meet the [1.05 target](implementation.md#performance-and-build-cost).
Neither paired median meets 1.00 in this series.

The guarded package at `0f085e65` passed the 671 ordinary and 107
declared-variant selections. Both binaries agreed on all 210 workflows
and reproduced the [pinned corpus results](#coverage-and-integration).
The allocation checks for 21 fixed machines and both layouts of 40
frame fixtures passed at `88cbd744`. At that revision the root race
suite with crosscheck ran in nine groups and the modeltest race suite
in three. The two later changes passed focused race and 386 checks.

### Sharing managed block bodies

The [generator](../../internal/ssac/general.go) now registers one
function per block shape. Each machine selects those functions into
a dispatch table. The executing frame supplies the instructions and
operands, so two machines can use different values at the same program
counter. A [regression test](../../model_binding_test.go) checks that
binding 33 blocks, including a partial tail, allocates just the table.

A finished model call or slice length can continue in the current
block. A dynamic call, a frame change or a suspension still leaves
the block. The following instruction has its own budget and memory
check. Bound loads, stores and addresses can skip the instruction
lookup when the memory check is disabled.

The [operand orderer](../../model_operandorder.go) uses the first
debug reference to identify the expression. Any later value reference
can prevent moving an address. Keeping both facts in one map entry
saves the list of references per value. Counting instructions and
debug references separately sizes the table and instruction buffer.

Allocation profiles of 5,000 fresh SparseHeap iterations with
`-test.memprofilerate=16384` attributed about 80,400 objects to
block binding before and 7,800 after. The instruction pass in the
operand orderer fell from about 440,100 objects to 127,800. These
are sampled estimates. The benchmarks give the totals per operation.

| Fresh operation | Previous guarded | Default | Guarded |
| --- | ---: | ---: | ---: |
| SparseHeap | 489 / 138,729 B | 410 / 134,809 B | 407 / 133,673 B |
| CompileSentinel | 223 / 54,932 B | 216 / 54,851 B | 215 / 54,628 B |

The [640 samples](frame-blocks.csv) use the [four benchmarks and
paired procedure](#managed-calls-and-branches). Use the order below
and reverse it on even rounds. Apply each experimental patch separately
to `0ba3accb` with `git apply --unidiff-zero`.

| CSV name | Build | Package binary in MB |
| --- | --- | ---: |
| model | Default at `4d3339c7` | 30.15 |
| before | Guarded at `4d3339c7` | 281.47 |
| direct | Guarded at `0ba3accb` with call continuation | 281.78 |
| trial | [Shared functions](frame-trial.patch) with instruction lookups | 277.93 |
| blocks | [Shared functions with direct memory operations](frame-blocks.patch) | 276.70 |
| eight | Same as blocks, changing FrameShape from four to eight entries | 288.22 |
| default | Default at `03fb637e` | 30.15 |
| guard | Guarded at `03fb637e`, including operand ordering changes | 276.67 |

The table shows median times in µs. The last column compares the
guarded and default builds at `03fb637e` by paired median and
one-sided 95% upper bound.

| Workload | Previous guarded | Default | Guarded | Guarded / default |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 17.44 | 17.20 | 17.42 | 1.013 / 1.019 |
| SparseHeapWarm | 6.673 | 6.755 | 6.788 | 1.004 / 1.011 |
| SparseHeap | 83.24 | 78.96 | 79.71 | 1.015 / 1.021 |
| CompileSentinel | 123.5 | 119.5 | 119.9 | 0.978 / 1.070 |

The 20 pairs agree on states, steps, runs and retained bytes for
both warm searches. Each used 19 allocations and 3,572 bytes.
Benchstat found that fresh SparseHeap improved 4.24% against the
previous guarded binary (p < 0.001). The default improved 3.40%
(p < 0.001). Warm SparseHeap slowed 1.72% in the guarded binary
(p = 0.004). The difference from the current default on that
workload was inconclusive (p = 0.082). Transfer was 1.24% slower
than the current default (p < 0.001). Both warm searches still
miss the [median target](implementation.md#performance-and-build-cost).

Continuing within the block after a call reduced SparseHeapWarm
time by 1.17% (p = 0.021). Moving instruction lookups into shared
functions then added 3.13% (p < 0.001). Skipping the lookups on
bound memory operations reduced binary size by 1.23 MB with no
clear timing effect (p ≥ 0.081). The eight-instruction experiment
reduced Transfer time by 3.12% relative to `blocks` (p < 0.001)
but grew the binary by 11.52 MB. SparseHeapWarm took 0.39% longer
(p = 0.050). Keep four for now and test longer sequences where
control can actually reach the later instructions.

CPU profiles for 300,000 Transfer searches under `Explore` showed
1.91 s in `Executor.run` before, 1.82 s after and 1.66 s in the
current default. For SparseHeapWarm the corresponding times were
0.70 s, 0.63 s and 0.62 s. These samples do not explain the small
warm regression. Repeat the timings after changing the dispatch
layout. Keep instruction charging, shared accesses, recovery and
replay in the comparison.

At `03fb637e` the guarded tests passed 671 ordinary and 107 declared
variant selections, all 210 workflows and the [pinned corpus](#coverage-and-integration).
The root suite ran in nine groups with race and crosscheck,
and modeltest ran in three with race. Modeltest and the examples
also passed with crosscheck. The focused 386 checks included call
outcomes, instruction budgets and operand ordering.

### Managed searches after visited storage changes

The [reusable tables](#reusing-visited-storage) belong to fixed
machines. The managed benchmarks in `internal/modeltest` still use
interned state IDs. Both layouts share traversal code, so these
benchmarks check how the larger traversal and new branch affect
the comparison with the default model. Transfer here has 25 states
and 37 steps. The row buffer has 1,387 states and 4,332 steps.

The [320 samples](managed-visited.csv) use the [four managed
benchmarks](#managed-calls-and-branches) at `e67d0431`. Both series
use one warmup and 20 pairs, with the default first on odd rounds.
Times in µs are medians from the first series. The last two columns
show paired median and upper 95% ratios against the default model.

| Workload | Default | Guarded | Guarded / default | Confirmation |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 17.41 | 17.60 | 1.009 / 1.014 | 1.011 / 1.015 |
| SparseHeapWarm | 6.762 | 6.653 | 0.985 / 1.002 | 0.981 / 0.984 |
| SparseHeap | 79.11 | 79.89 | 1.003 / 1.013 | 1.012 / 1.016 |
| CompileSentinel | 118.2 | 122.1 | 1.022 / 1.058 | 1.033 / 1.075 |

Warm SparseHeap met both timing targets in both series. Benchstat
measured a 1.61% and 1.78% improvement against the default. Transfer
remained 1.08% and 1.06% slower (both p < 0.001). Both warm searches
still used 19 allocations and 3,572 bytes, and agreed on graph size
and retained bytes. The two CompileSentinel comparisons were
inconclusive (p = 0.301 and 0.134) and missed the upper bound.
These comparisons cannot attribute a change to block generation.

The guarded package binary grew from 276.69 MB at `bf52e995` to
281.18 MB, about 1.6%. The same 1,420 setup registration files built
in each run. All 671 ordinary and 107 declared-variant selections
passed, along with the 185 targeted checks.

### Ending managed blocks at changes of control

[Generated blocks](../../internal/ssac/general.go) now stop at
branches, returns, panics, channel operations, goroutine launches
and deferred call dispatch. An ordinary call can still continue
locally when it finishes immediately. Each PC selects the shared
function and an offset, including on resumption after a shared
access. The [binding tests](../../model_binding_test.go) enter
every slot after an unaligned boundary, across a full block and
into a short tail. The compiler still inlines `EnterInstruction` and the
block key used in the map lookup does not escape.

The [240 samples](managed-length.csv) isolate block length. Apply the
production Go changes in `c3a5af01` to `0f2030dd` without the global
and operand analysis changes. For the shorter trial change the width
of `FrameShape` from eight to four. Run the three guarded builds in
table order and reverse on even rounds, using the [same four
benchmarks](#managed-searches-after-visited-storage-changes). Times
are medians in µs over 20 pairs.

| Layout | Package MB | Transfer | SparseHeapWarm | SparseHeap | CompileSentinel |
| --- | ---: | ---: | ---: | ---: | ---: |
| Fixed chunks of four | 281.18 | 17.67 | 6.667 | 80.09 | 120.1 |
| Up to four | 278.15 | 17.65 | 6.626 | 80.35 | 119.2 |
| Up to eight | 284.95 | 17.38 | 6.518 | 80.34 | 123.9 |

Against the fixed chunks, up to eight reduced Transfer time by
1.67% (p < 0.001) and SparseHeapWarm by 2.23% (p = 0.001).
The paired medians and one-sided upper 95% ratios were 0.980 / 0.983
and 0.992 / 0.998. The shorter blocks had no clear timing effect.
Neither length clearly changed fresh operation times. Both added
352 bytes to fresh SparseHeap and 80 bytes to CompileSentinel for
the larger dispatch tables. The eight-operation limit costs 3.77 MB
in the guarded binary, compared with 11.52 MB in the [earlier
fixed-chunk trial](#sharing-managed-block-bodies).

The [frame survey](#managed-frame-coverage) at `c3a5af01` emitted
3,347 shapes across the same 1,012 ordinary and 169 two-parameter
setups. All 28 managed-only selections passed.

### Reusing analysis when compiling fresh machines

CPU profiles of 30,000 fresh CompileSentinel iterations showed
repeated scans over the package's test functions to find uses of
three globals. The [scope index](../../model_globalscope.go) now
records each variable's users during initialization, before a
scenario and outside initialization. It preserves the scan order
and checks callers of initializer helpers that write a global
even when the caller never mentions the variable.

For SparseHeap, the [operand orderer](../../model_operandorder.go)
walked the syntax tree on every compilation. Its syntax pass and
instruction scan accounted for over two million sampled allocations
across 30,000 iterations. The loaded program now caches a completed
order per SSA function. This includes a nil result when the compiler
can keep the original order. A refusal still reports the source
location. A source edit creates a different program, and each
machine still selects its own bindings and register slots.

Both changes apply to the default model as well as managed frames.
The [480 samples](managed-analysis.csv) cover the four [managed
benchmarks](#managed-searches-after-visited-storage-changes). In
the first series the order on odd rounds was the default and
guarded builds at `c3a5af01` (`modern`, `guard`), then the guarded
and default builds at `0f2030dd` (`before`, `default`). Use the
reverse order on even rounds. The second series compares only
the two builds at `c3a5af01`. Each series used one warmup, 20
pairs and 100 ms per benchmark on CPUs 0–7 with eight Go processors.
Times in µs use the first series. The last columns give the paired
median and upper 95% ratios against the current default.

| Workload | Previous guarded | Default | Guarded | Guarded / default | Confirmation |
| --- | ---: | ---: | ---: | ---: | ---: |
| Transfer | 17.40 | 17.15 | 17.41 | 1.018 / 1.021 | 1.024 / 1.026 |
| SparseHeapWarm | 6.566 | 6.892 | 6.488 | 0.945 / 0.948 | 0.946 / 0.953 |
| SparseHeap | 80.35 | 52.96 | 53.72 | 1.014 / 1.024 | 1.017 / 1.022 |
| CompileSentinel | 122.09 | 20.79 | 21.44 | 1.037 / 1.055 | 1.029 / 1.051 |

Compared with the previous guarded build, fresh SparseHeap took
33.14% less time and CompileSentinel took 82.44% less (both
p < 0.001). SparseHeap fell from 407 allocations and 133,673 bytes
to 316 and 92,414. CompileSentinel fell from 215 allocations and
54,628 bytes to 183 and 48,242. These savings come with a package
index and cached operand orders that live as long as the loaded
program. They do not measure the cost of the initial load.

The combined build showed no clear improvement against the previous
guarded build on either warm search (p = 0.274 and 0.108). The
isolated block gains did not carry over. Against the current default,
warm SparseHeap was 5.86% and 5.28% faster in the two series. Transfer
was 1.51% and 2.30% slower. All warm runs agreed on the graph, retained
bytes, 19 allocations and 3,572 bytes per search. Both fresh operations
still missed the median target and CompileSentinel also missed the upper
bound. The 1,420 setup registrations built into a 284.96 MB executable.

### Memory retained by function layouts and frame bindings

The [function layout](../../model_compile.go) at `636170f3` shares
the instruction order, register numbers, names and liveness analysis
of each SSA function across machines in the same loaded program.
The reference runner builds its own layout. Package initializers also
need private layouts because folding global arrays can remove stores.

At `92cea65c` the [managed compiler](../../model_compiled.go) also
shares operands, literals, branch edges and generated bodies for
the same function and block registry. It binds call overrides and
unused callbacks separately. Deferred operation indices and directive
gaps depend on the machine, so functions using them keep private
bindings. Each machine owns its saved registers, heap and state IDs.

The [44 samples](row-cache.csv) measure the first row-buffer storage
search after compiling an unrelated group in the same package.
The group forces both runners to load the SSA program before the
measurement. Warming up with a single fixed actor instead charged
package loading to the compiled search. Each column gives median
additional Go heap bytes from the same starting point.

| Version | Runner | After compile | After search | Live machine | After dropping machine |
| --- | --- | ---: | ---: | ---: | ---: |
| `40710714` | Default | 912,696 | 1,130,968 | 448,664 | 293,192 |
| `92cea65c` | Default | 913,560 | 1,132,136 | 449,960 | 313,408 |
| `40710714` | Compiled | 1,027,240 | 1,139,248 | 455,992 | 293,544 |
| `92cea65c` | Compiled | 1,031,480 | 1,143,488 | 460,296 | 336,096 |

After dropping the machine, the default process retained 20,216
more bytes and the compiled process retained 42,552 more bytes.
Both reuse that data when compiling the same functions again. The
amount retained depends on the functions a package exercises.

Apply [the instrumentation](row-cache.patch) at each revision with
`git apply --unidiff-zero`. Build the row-buffer test binary and use
the [memory procedure](#first-row-buffer-search-and-peak-memory) with
`storage` alone. Run 11 fresh processes per combination of version
and runner. The first two readings have automatic GC disabled. The
last two follow forced collections, first with the machine and options
kept alive, then after their last use.

### Managed searches with shared bindings

The [400 samples](managed-bindings.csv) use the [four managed
benchmarks](#managed-calls-and-branches) with one warmup, 20 alternating
pairs, 100 ms per benchmark and eight Go processors on CPUs 0–7.
The first series ran the default and guarded builds at `92cea65c`
(`bound`, `boundguard`), then the guarded build at `636170f3` (`guard`)
on odd rounds and reversed that order on even rounds. The confirmation
series repeated the comparison at `92cea65c` alone. Times in µs use
the first series. Ratios give the paired median and upper 95% bound
against the default in each series.

| Workload | Default | Guarded | Guarded / default | Confirmation |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 17.51 | 17.90 | 1.021 / 1.026 | 1.022 / 1.024 |
| SparseHeapWarm | 6.778 | 6.630 | 0.978 / 0.988 | 0.981 / 0.983 |
| SparseHeap | 38.05 | 33.51 | 0.881 / 0.894 | 0.869 / 0.879 |
| CompileSentinel | 18.41 | 16.91 | 0.916 / 0.923 | 0.933 / 0.939 |

Both fresh workloads and warm SparseHeap met both timing targets
twice. Warm Transfer missed the median target by about 2%. Both
warm searches kept the same graph, retained bytes, 19 allocations
and 3,572 bytes per search.

Compared with the guarded build that shared only layouts, binding
once cut fresh SparseHeap time by 13.08% and CompileSentinel time
by 10.67% (both p < 0.001). SparseHeap fell from 277 allocations
and 81,867 bytes to 257 and 70,562. CompileSentinel fell from 158
allocations and 45,905 bytes to 147 and 40,001. Transfer showed
no clear change (p = 0.262). SparseHeapWarm took 1.05% longer
(p < 0.001) while remaining faster than the default. These timings
exclude the initial load and [retained package data](#memory-retained-by-function-layouts-and-frame-bindings).

The guarded package with 1,420 setup registrations passed all 671
ordinary selections and 185 targeted checks. The separate managed
build ran all 28 checks. The [pinned corpus](#coverage-and-integration)
kept the same outcomes. The race and crosscheck run covered 815
root and 781 modeltest selections, including 11 and 31 skips.
One group timed out after finishing TestLaneFull. Splitting the
remaining 102 modeltest names into three groups completed the run.

### Reusing saved continuations

When another schedule suspends at the same instruction, the
[frame saver](../../model_state.go) compares the entire continuation
with the last one saved there. An exact match reuses the saved frames
without interning the tuple again. [Actor identity](../../model_snapshot.go)
still checks the wait fields. A notification can change a parked
actor without running it. The cache adds one 32-bit index to each
live register layout. Both runners use it.

In the generated child, [EnterInstruction](../../boundary_blocks.go) now
looks up the instruction only when a shared access could park.
Go 1.27.5 reported an inlining cost of 75, down from 81 against
a budget of 80. The [boundary test](../../internal/ssac/testdata/boundary/frames_test.go)
checks instruction limits through recovery in both memory modes.

The [320 samples](managed-continuations.csv) compare the default
and guarded binaries at `c3b00585`. Each series used one warmup
and 20 alternating pairs, default first on odd rounds, with 100 ms
per benchmark and eight Go processors on CPUs 0–7. Times are medians
in µs from the first series. The last columns give the paired median
and one-sided 95% upper bound in each series.

| Workload | Default | Guarded | Guarded / default | Confirmation |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 17.05 | 16.67 | 0.980 / 0.987 | 1.008 / 1.015 |
| SparseHeapWarm | 6.670 | 6.482 | 0.960 / 0.974 | 0.942 / 0.952 |
| SparseHeap | 38.01 | 33.19 | 0.871 / 0.878 | 0.868 / 0.877 |
| CompileSentinel | 18.43 | 16.72 | 0.906 / 0.920 | 0.927 / 0.935 |

Both SparseHeap searches and CompileSentinel met both timing targets
twice. Warm Transfer was 2.0% faster in one series and 0.8% slower
in the other. The guarded median changed by 0.06 µs between series
while the default changed by 0.60 µs. Both upper bounds were below
1.05. Keep the median target open until the result repeats.

Both warm searches kept 19 allocations and 3,572 bytes per search.
Transfer retained 9,592 bytes over 25 states, 37 steps and 14 runs.
SparseHeapWarm retained 9,317 bytes over six states and six steps.
The guarded fresh searches used 257 allocations and 70,594 bytes
for SparseHeap and 147 allocations and 40,017 bytes for CompileSentinel.

The guarded package passed all 671 ordinary selections and 185 targeted
checks. The separate builds passed all 107 declared selections and 28
managed-only tests. The [pinned comparisons](#coverage-and-integration)
kept their previous results. All 24 fixed transition checks and 80
caller frame measurements reported zero allocations per pass.
The race and crosscheck suites covered 815 root and 781 modeltest
selections with 11 and 31 skips. The separate non-race crosscheck
covered the skipped model tests except the opt-in Go corpus, which
ran in the pinned comparison.

### Managed searches after the mutex group change

The [320 samples](managed-groups.csv) at `8c152789` use the
[continuation study procedure](#reusing-saved-continuations).
Times are medians in µs from the first series. The last two columns
show the paired median ratio and one-sided upper 95% bound in each
series of 20 alternating pairs. The bounds here and in the two
row-buffer timing tables use 10,000 resamples of the paired ratios
with Python's `random.Random(42)`, taking the 9,500th sorted median.

| Workload | Default | Guarded | Guarded / default | Confirmation |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 16.55 | 16.60 | 1.006 / 1.012 | 1.008 / 1.012 |
| SparseHeapWarm | 6.845 | 6.342 | 0.932 / 0.951 | 0.943 / 0.949 |
| SparseHeap | 38.21 | 33.31 | 0.872 / 0.881 | 0.872 / 0.874 |
| CompileSentinel | 18.19 | 16.82 | 0.912 / 0.927 | 0.923 / 0.950 |

Warm Transfer missed the median target twice. Benchstat found
p = 0.110 in the first series and p = 0.002 in the second.
Both runners took 19 allocations and 3,572 bytes per search
for both warm workloads. Transfer kept 9,592 bytes over 25 states,
37 steps and 14 runs. This is a separate workload from the
[fixed row buffer](#first-searches-with-typed-mutex-groups).

CPU profiles of 250,000 warm Transfer searches put 4.09 s under
`Explore` in the default model and 4.12 s in the guarded binary.
Actor execution took 1.46 s and 1.48 s respectively. Freezing took
1.15 s and 1.11 s. These differences are too small to identify a
single cause from the profiles.

The guarded package with 1,420 setup registrations grew from
283,555,130 to 289,226,249 bytes. It passed 671 ordinary selections
and 185 targeted checks. The separate builds passed all 107 declared
selections and 28 managed-only tests. The [pinned comparisons](#coverage-and-integration)
kept their previous results. All 24 fixed transition and 80 caller
frame checks reported zero allocations per pass.

The combined race and crosscheck run covered 816 root and 781
modeltest selections, with 11 opt-in studies and 31 model tests
skipped. A separate race run covered 805 and 781 selections with
the same skip counts. The non-race modeltest crosscheck passed 780
and skipped only the Go corpus, which ran in the pinned comparison.

### Repeated searches with typed mutex groups

The [400 samples](group-controls.csv) at `3e1e5638` repeat full
searches on an existing machine. Use the same warmup, pair order,
duration and CPU settings as for the managed searches. Run the
reference first on odd rounds. Both layouts use the corresponding
saved plan layout for PageHits and Latency. The other four use
the default model. Each pair checked the step count from the
corresponding graph test. Times are medians in µs. Ratios give
the paired median and upper 95% bound.

| Workload | Steps | Reference copy / compact | Copy | Compact | Copy / reference | Compact / reference |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| PageHits | 2,804 | 191 / 266 | 128 | 183 | 0.670 / 0.672 | 0.689 / 0.694 |
| Latency | 2,994 | 14,798 / 447 | 187 | 197 | 0.013 / 0.013 | 0.441 / 0.443 |
| Row buffer | 4,332 | 2,093 | 456 | 649 | 0.218 / 0.218 | 0.309 / 0.310 |
| JobResult | 32 | 19.78 | 5.488 | 7.739 | 0.278 / 0.280 | 0.391 / 0.394 |
| QueuedResult | 33 | 24.57 | 4.207 | 6.257 | 0.171 / 0.172 | 0.254 / 0.257 |
| Stream | 34 | 20.43 | 3.962 | 7.688 | 0.194 / 0.195 | 0.375 / 0.379 |

The fastest compiled layout was full copies for all six workloads.
The fastest saved Latency plan was compact. Comparing those two
layouts gives 0.418 / 0.421. The channel plans use [different
choices](groups.md#channel-scheduling-differences). The saved
row-buffer plan took 2,350 steps on 775 states and 1,576 runs.
Neither comparison can establish parity with those plans.

### Repeated searches after paging wide snapshots

The [400 fixed samples](paged-controls.csv) at `a8a9e023` repeat the
[matched comparisons](#repeated-searches-with-typed-mutex-groups).
Every pair checked its step count. The ratios give the paired median
and one-sided upper 95% bound. Both layouts met both timing targets
on all six graphs. Full copies were fastest. For Latency the fastest
plan was compact, giving 0.416 / 0.418 for compiled copies against
that plan.

| Workload | Reference | Copy / reference | Compact / reference |
| --- | --- | ---: | ---: |
| PageHits | Saved plan, same mode | 0.664 / 0.674 | 0.838 / 0.847 |
| Latency | Saved plan, same mode | 0.013 / 0.013 | 0.441 / 0.443 |
| Row buffer | Default model | 0.219 / 0.219 | 0.312 / 0.313 |
| JobResult | Default model | 0.275 / 0.277 | 0.379 / 0.384 |
| QueuedResult | Default model | 0.171 / 0.173 | 0.250 / 0.253 |
| Stream | Default model | 0.198 / 0.203 | 0.382 / 0.387 |

The [320 managed samples](managed-pages.csv) use the
[managed procedure](#managed-searches-after-the-mutex-group-change).
The first two columns give median times from the first series.
Warm Transfer still missed the median target in both series.

| Workload | Default µs | Guarded µs | Guarded / default | Confirmation |
| --- | ---: | ---: | ---: | ---: |
| Transfer | 16.56 | 16.63 | 1.003 / 1.015 | 1.009 / 1.013 |
| SparseHeapWarm | 6.769 | 6.433 | 0.949 / 0.959 | 0.937 / 0.958 |
| SparseHeap | 38.03 | 33.34 | 0.873 / 0.879 | 0.876 / 0.879 |
| CompileSentinel | 18.45 | 16.94 | 0.921 / 0.933 | 0.935 / 0.950 |

The guarded package grew from 289,226,249 to 290,952,681 bytes.
It passed all 671 ordinary selections and 185 targeted checks.
The eight variant groups passed all 107 selections. All 104 fixed
transition and caller frame checks reported zero allocations per
pass. Race tests covered 807 root and 781 modeltest selections with
11 and 31 skips. Crosscheck covered 818 and 781 selections with 11
and one skip respectively. Focused 386 checks covered collisions,
page growth, public IDs and row-buffer replay.

### Binding deferred arguments and return pairs

[Managed frames](boundary.md#which-compiled-code-runs) can now
read a single deferred argument and a pair of results directly
from the current frame. The [binding test](../../model_binding_test.go)
checks that instructions needing another operand or a string ID
still take the general path. The [execution test](../../internal/ssac/testdata/boundary/frames_test.go)
changes the receiver after deferring an unlock, parks, returns two
values and repeats with the locks exchanged. Both memory modes
and all three model modes passed.

The [480 samples](managed-exits.csv) repeat the [managed timing
procedure](#managed-searches-after-the-mutex-group-change). At
`0417d3c6` two series compared the guarded and default models.
Between them a third series compared the guarded builds at
`a8a9e023` and `0417d3c6`. Each series alternated the order for
20 pairs after a warmup. Times are medians from the first series.
Ratios give the paired median and upper 95% bound.

| Workload | Default µs | Guarded µs | Guarded / default | Confirmation | Guarded / previous |
| --- | ---: | ---: | ---: | ---: | ---: |
| Transfer | 16.50 | 16.40 | 0.992 / 0.997 | 0.997 / 1.004 | 0.993 / 0.999 |
| SparseHeapWarm | 6.731 | 6.439 | 0.951 / 0.973 | 0.959 / 0.972 | 0.991 / 0.996 |
| SparseHeap | 38.20 | 33.32 | 0.875 / 0.884 | 0.874 / 0.879 | 1.010 / 1.017 |
| CompileSentinel | 18.41 | 16.96 | 0.913 / 0.940 | 0.950 / 0.955 | 1.014 / 1.024 |

All four managed workloads met both timing targets against the
default in both series. Treat warm Transfer as a tie. Benchstat
measured a 0.64% improvement in the first series (p = 0.008) and
found no clear difference in the second (p = 0.947). In the
confirmation the two sample medians differed by 3 ns.

Against the prior compiled build, benchstat measured reductions of
0.78% for warm Transfer (p = 0.005) and 0.74% for SparseHeapWarm
(p < 0.001). The fresh SparseHeap and CompileSentinel differences
were inconclusive (p = 0.172 and 0.512). Both warm searches still
took 19 allocations and 3,572 bytes. Transfer retained 9,592 bytes
for 25 states, 37 steps and 14 runs. SparseHeapWarm retained 9,317
bytes for six states, six steps and one run.

The guarded package grew by 5,232 bytes to 290,957,913 bytes. It
passed 671 ordinary selections and 185 targeted checks. The eight
variant groups passed all 107 selections. The [pinned Go and x/sync
comparisons](#coverage-and-integration) matched their baselines.
The race suite covered 808 root and 781 modeltest selections with
11 and 31 skips. Focused crosscheck and 386 runs included the new
frame tests.

### Matched channel searches

The [graph tests](../../compiled_channel_test.go) check all 39
JobResult, 39 QueuedResult and 122 Stream schedules and the merged
search counts below. The saved schedgen plans use [different
scheduling rules](groups.md#channel-scheduling-differences). The
matched reference here is the default model. Each timing in µs
covers one repeated merged search. The last two columns give the
paired median and upper 95% ratios against the model.

| Scenario | States / steps / runs | Model | Copy | Compact | Copy / model | Compact / model |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| JobResult | 18 / 32 / 16 | 20.57 | 5.399 | 7.612 | 0.262 / 0.264 | 0.371 / 0.374 |
| QueuedResult | 20 / 33 / 16 | 24.70 | 4.224 | 6.053 | 0.172 / 0.172 | 0.246 / 0.248 |
| Stream | 22 / 34 / 13 | 21.65 | 3.983 | 7.677 | 0.183 / 0.185 | 0.354 / 0.358 |

Full copies were fastest on all three. They used 16, 16 and 17
allocations per search against 155, 291 and 170 for the model.
Both layouts beat the model in all three pairs (p < 0.001).
Compact searches kept less idle workspace, between 960 and 1,664
bytes compared with 2,240 to 5,312 bytes for copies.

The [180 samples](channel-pairs.csv) use the [benchmark builds](../../compiled_bench_test.go)
at `e7791c1b` with `SCHEDTEST_STUDY_CHANNELS=1`,
`SCHEDTEST_STUDY_BUILD=1` and `SCHEDTEST_STUDY_BENCH` set to a
temporary directory. Run the model and fixed binaries in
`examples/selectcase` with `-test.run='^$' -test.bench=^BenchmarkStudy
-test.benchmem -test.benchtime=100ms` on CPUs 0–7 with eight Go
processors. After one warmup, run 20 rounds in table order, with
model first on odd rounds and fixed first on even rounds. The
fixed binary runs copy then compact. Workspace is idle capacity
after the timed loop in bytes. Zero means no reusable table.

### Row buffer scheduling

The [graph comparison](../../internal/ssac/testdata/fixed/rowbuffer.txt)
explains the difference between the two-reader, two-writer row
buffer and its saved Transfer plan. The model starts before the first
lock in each method. The plan starts at that lock. The model also
allows a step between the last reader's broadcasts to space and
ready. The reader still holds the mutex there. Other actors can
enter their methods but cannot acquire the lock.

Adding an entry bit per actor and the identity of the finishing
reader to the saved plan state gives a one-to-one mapping to the
model states. The test walks every pair and checks each actor's
variant count and every state merge in the default and interpreted
models. It checks row contents in the plan at every step. Actor
labels and raw model heap values are outside this comparison.

| Graph | States including initial | Steps |
| --- | ---: | ---: |
| Saved plan | 776 | 2,350 |
| Plan with entry and final broadcast steps | 1,388 | 4,332 |
| Model | 1,388 | 4,332 |
| Compiled SSA | 1,388 | 4,332 |

The [compiled comparison](../../compiled_row_buffer_test.go) checks the
mapping in both directions against both interpreter modes. It checks
one outgoing edge per choice at each state and avoids expanding all
20,413,229,920 complete schedules. The [interruptible version](../../examples/rowbuffer/buffer_sched_test.go)
starts the timeout delay at actor entry. All three machines agree on
49,585 states including entry and 180,748 transitions. Both stop
reasons are reachable after zero, one or two rows. Replaying a full
ring with two waiting readers lets either contender win even when
the timer has already expired.

Of the 4,332 model steps, 734 enter a method and eight finish the
final broadcast and unlock. The remaining 3,590 include repetitions
of plan steps with different actors still at entry. Dropping the
extra fields leaves all 776 plan states. Run the comparison with
`go test -count=1 -run '^TestCompiled(CompiledRowBuffer|RowBufferSchedules)$' .`.

### Matched searches after the example migrations

At `889600cd` the fastest PageHits search used full copies and beat
its saved plan in both series. Latency was fastest with compact
rollback. Its paired median ratio exceeded the retirement target of
1.00 in both series, even though its upper bounds stayed below 1.05.

The table reports the median of compiled time divided by baseline
time for each pair, followed by its one-sided 95% upper bound.
PageHits and Latency use their saved plans. Transfer uses the default
model because the saved plan runs a different graph. State counts
exclude the initial state, as reported by `Stats.States`.

| Workload | States | Steps | First series | Confirmation |
| --- | ---: | ---: | ---: | ---: |
| PageHits copy | 1,120 | 2,804 | 0.963 / 0.967 | 0.972 / 0.983 |
| PageHits compact | 1,120 | 2,804 | 0.987 / 0.993 | 0.991 / 1.001 |
| Latency copy | 1,014 | 2,994 | 1.006 / 1.029 | 0.987 / 1.009 |
| Latency compact | 1,014 | 2,994 | 1.007 / 1.014 | 1.013 / 1.016 |
| Transfer copy | 1,387 | 4,332 | 0.256 / 0.258 | 0.258 / 0.258 |

Benchstat found PageHits copy faster by 4.42% and 2.62% in the
two series. The first run put Latency compact 0.85% behind its plan
(p = 0.026). The confirmation was inconclusive (p = 0.211), as
were the two Latency copy runs. The first PageHits compact result
also failed to repeat at the 5% significance level.

Transfer took 634 µs versus 2,480 µs per complete search in the first
series, and 636 µs versus 2,477 µs in the second. It used 1,427
allocations versus 8,685 but allocated about 469 KiB versus 276 KiB.
These totals include the visited table. The [transition
measurements](#do-transitions-allocate) exclude that table.

The [400 samples](matched-search.csv) come from linux/amd64, Go 1.27.5,
AMD Ryzen 9 9950X3D2. Build the [benchmark binaries](../../compiled_bench_test.go)
with `SCHEDTEST_STUDY_BUILD=1` and `SCHEDTEST_STUDY_BENCH` set to an
output directory. Set `SCHEDTEST_STUDY_FIXED=1` for PageHits and
Latency to enable both layouts. Leave it unset for transferFixed.
Run from each example directory on CPUs 0–7 with `GOMAXPROCS=8`
and `GOMEMLIMIT=4GiB`. Each series ran 20 rounds in table order,
invoking both binaries for each workload with
`-test.run=^$ -test.bench=^BenchmarkStudy -test.benchmem -test.benchtime=100ms`.
The baseline ran first on odd rounds and second on even rounds.
The [bootstrap procedure](mutexes.md#reproduction) resamples whole
pairs. These times exclude building the binaries and loading the model.

### Strided array snapshots

At `044e17de`, the [fixed compiler](../../internal/ssac/stride.go)
stores three integers for Latency. Actors and invariants only access
multiples of 2,048 in the 4,097-element histogram. The compiler
requires an in-bounds proof for each access and keeps the full array
for indirect references, initialization writes and SharedMemory.
The journal uses physical slots. Diagnostic replay maps them back to
the original indices.

`TestCompiledMatchedSchedules` reconstructed all 4,097 buckets at each
comparison with the saved schedgen plan. The walk matched 1,014 states
excluding entry, 2,994 steps and 1,990 runs. The copied key shrank
from 32,840 to 88 bytes. In separate three-second CPU profiles of
compact search, array updates fell from 39.5% to 12.2% of samples.

| Compiled time / schedgen time | Median / upper 95% | Confirmation |
| --- | ---: | ---: |
| Latency copy | 0.018 / 0.019 | 0.018 / 0.019 |
| Latency compact | 0.526 / 0.533 | 0.530 / 0.536 |
| PageHits copy | 0.975 / 0.976 | 0.979 / 0.987 |
| PageHits compact | 0.885 / 0.896 | 0.887 / 0.896 |

All four comparisons meet the timing targets. Compact Latency took
234 µs against 445 µs for the plan in the first series. It allocated
136,896 bytes in 101 allocations against 299,906 bytes in 104.
Full copies took 268 µs against 14.58 ms. PageHits still ran fastest
with copies, at 186 µs against 192 µs. Its layout did not change.
These results cover two matched graphs. Arrays with arbitrary indices
still pay the full cost of sparse updates.

The [400 samples](stride-search.csv) follow the preceding procedure.
Each round ran PageHits then Latency, both with
`SCHEDTEST_STUDY_FIXED=1`. Latency included the prior compiled binary
at `0aa99d0c` after the plan and fixed binaries, reversing all three on
even rounds. Compact search took 443 µs in that prior build, giving
a paired ratio of 0.529 and an upper bound of 0.531 for the new build.

### Row buffer search allocations

The row buffer example uses `transferFixed`, a fixed-layout search over
the original methods. Its baseline is the default model. The saved
schedgen plan has a [different graph](#row-buffer-scheduling). The
managed Transfer benchmark in `internal/modeltest` is a separate
experiment.

All searches below ran 4,332 steps, reaching 1,387 states after
entry and 2,946 runs. These are warm medians per search from the
first series. The final column gives the paired median time ratio
against the default model and its one-sided upper 95% bound.

| Layout | Time | Bytes | Allocations | Median / upper 95% |
| --- | ---: | ---: | ---: | ---: |
| Default model | 2,225 µs | 5,684 | 21 | 1.000 |
| Fixed copy | 633 µs | 479,755 | 1,427 | 0.284 / 0.284 |
| Fixed compact | 751 µs | 350,632 | 183 | 0.336 / 0.339 |
| Fixed copy with expected states | 553 µs | 442,287 | 1,411 | 0.248 / 0.249 |
| Fixed compact with expected states | 702 µs | 149,800 | 169 | 0.314 / 0.316 |

At `80b0db69` the compiler journals one or two scalar elements as a
single value. Transfer previously interned individual elements and
their parent on row copies. Compact time fell from 1,015 to 751 µs
and allocations from 231 to 183. The paired median and upper bound
against the previous build were 0.738 / 0.745 and 0.743 / 0.753 on
confirmation. Copy time was unchanged across builds (benchstat
p = 0.925 and p = 1.000). The second series measured 638 µs for
copies and 758 µs for compact search against 2,235 µs for the model.

The [transition checks](#do-transitions-allocate) isolate the cost of
the actor code. It allocates nothing over this graph. The 264-byte
copied snapshot is a map key. In the initial copy profile, claiming
visited states accounted for 98.5% of allocated bytes. In compact
search, growing the [visited table](../../visited.go) accounted for
93.8%. Reserving the known number of states reduced that cost, but
the initial reservation still used 86.9% of allocated bytes.

The default model retains interned states between searches. Its
storage estimate after warmup was 63,201 bytes. Its per-search
allocation count has fallen from 8,685 in the earlier series to 21.
The fixed machine still builds a fresh visited table on each search.
The remaining gap is in repeated search storage. The table above
excludes setup and retained memory.

The [280 samples](row-search.csv) use the same machine and bootstrap
procedure as the strided arrays. Build with `SCHEDTEST_STUDY_ROWS=1`
and leave `SCHEDTEST_STUDY_FIXED` unset. Run the model, previous
fixed build at `cd6c67d9`, current fixed build and reserved build in
order on odd rounds and reverse the order on even rounds. The
reserved run sets `ExpectedStates` to 1,387. It assumes prior knowledge
of this graph.

### Reusing visited storage

At `e67d0431` the fixed compiler's machines reuse [visited
storage](../../visited.go) between calls to Explore. Full copies
were fastest on all three warm searches, including Latency. In
the [earlier measurements](#row-buffer-search-allocations), map
insertion allocated a 264-byte key for every new row buffer state.
A copy search now stores keys together and compares the entire
snapshot at each occupied slot in the probe sequence. A compact
search resets the index over rows of component IDs.

The [760 samples](visited-search.csv) cover two series of 20 rounds.
The first table gives the median per complete search before and
after reuse in the first series. The last column gives the idle
capacity in bytes of the key or ID array and its index. This memory
remains available to the next search on the same machine.

| Workload | Time in µs | Allocated bytes | Allocations | Idle bytes |
| --- | ---: | ---: | ---: | ---: |
| PageHits copy | 185 → 128 | 396,711 → 3,996 | 39 → 17 | 97,792 |
| PageHits compact | 214 → 184 | 145,760 → 11,712 | 118 → 102 | 65,536 |
| Latency copy | 269 → 181 | 434,346 → 4,041 | 39 → 17 | 97,424 |
| Latency compact | 234 → 197 | 136,896 → 8,800 | 101 → 85 | 65,536 |
| Transfer copy | 633 → 454 | 479,755 → 7,250 | 1,427 → 18 | 374,360 |
| Transfer compact | 749 → 668 | 350,632 → 18,728 | 183 → 167 | 163,840 |

All six time improvements repeated with benchstat p < 0.001.
The second table gives the paired median ratio and one-sided upper
95% bound against an independent baseline. PageHits and Latency
use the saved schedgen plans in the same mode. Transfer uses the
default model on the [matching graph](#row-buffer-scheduling).
All samples reported 2,804, 2,994 and 4,332 steps respectively.

| Workload | Compiled / baseline | Confirmation |
| --- | ---: | ---: |
| PageHits copy | 0.659 / 0.666 | 0.655 / 0.665 |
| PageHits compact | 0.831 / 0.838 | 0.836 / 0.839 |
| Latency copy | 0.012 / 0.012 | 0.012 / 0.013 |
| Latency compact | 0.439 / 0.441 | 0.437 / 0.440 |
| Transfer copy | 0.207 / 0.207 | 0.206 / 0.207 |
| Transfer compact | 0.303 / 0.304 | 0.301 / 0.302 |

The fastest Latency comparison across modes was 181 µs for copies
against 450 µs for compact schedgen. The default row buffer model
took 2,200 µs and allocated 5,684 bytes in 21 allocations. Its
63,201-byte snapshot payload estimate and the idle capacity above
measure different parts of memory. Neither measures peak RSS.

Without a hint, a cold copy search uses an ordinary map. The next
search allocates the arrays using the previous count, even if it
came from a partial walk. That allocation falls inside the timed
loop. Reserving 1,387 states before warmup moved it outside the loop
and gave 452 µs and 5,812 bytes per search. When a later search
outgrows its array, each lookup checks the array before consulting
the overflow map. The [tests](../../visited_test.go) force hash
collisions and verify that releasing the array clears references.

To separate startup from the timed loop, I measured the change in
`runtime.MemStats.TotalAlloc` around three successive calls to
`Explore` on each fresh machine. The table gives median bytes across
11 fresh processes per build with one Go processor and automatic
garbage collection disabled. It excludes machine construction.
The previous build allocated the first column on every call.
The new build used exactly as many bytes on the first search.

| Workload | First | Second | Third |
| --- | ---: | ---: | ---: |
| PageHits copy | 396,712 | 102,256 | 3,904 |
| PageHits compact | 145,776 | 11,728 | 11,728 |
| Latency copy | 434,344 | 102,256 | 3,904 |
| Latency compact | 136,904 | 8,808 | 8,808 |
| Transfer copy | 479,736 | 382,704 | 5,824 |
| Transfer compact | 350,648 | 18,744 | 18,744 |

Each machine retains at most one idle table per layout, with a
1 MiB capacity limit each. The two capacities add when both layouts
run. A [nested or concurrent search](../../boundary_execution_test.go)
can allocate another active table. The lock only protects checkout
and return. Multi-worker searches still use the ordinary shared map.

Use the machine, options and [bootstrap procedure](mutexes.md#reproduction)
from the preceding comparisons. Each round ran PageHits, Latency
and then the row buffer. On odd rounds each ran its baseline,
the fixed binary at `bf52e995`, then the new fixed binary. The
row buffer also ran the new reserved binary last. Reverse the
binary order within each workload on even rounds. The separate
`B/workspace` metric at `ed646014` reports idle capacity after each
[benchmark](../../compiled_bench_test.go).

### First row-buffer search and peak memory

[The storage test](../../examples/rowbuffer/transfer_test.go) checks the
same 1,387 states, 4,332 steps and 2,946 runs through the public ID
view and across five serialized checkpoint round trips. It uses
`transferFixed`, the same actors as Transfer without the invariant
or terminal predicate. Asking for storage or a checkpoint keeps
the campaign on the ID view. The direct and compact searches can
use typed snapshots.

The [140 timing samples](row-first.csv) at `27c873c0` include machine
construction and the first search after package loading. Each
benchmark checks the full graph counts. Run the uninstrumented
row-buffer test binary with `-test.run='^$'`, `-test.benchmem` and
`-test.benchtime=100ms` on CPUs 0–7 with eight Go processors. Use
`-test.bench=^BenchmarkTransferModel$` then
`-test.bench=^BenchmarkTransferFirst$` on odd rounds and reverse the
order on even rounds. Discard a warmup before 20 paired rounds.
The compact search uses the default direct search as its reference.
Times are medians in µs. Ratios give the paired median and upper
95% bound.

| Search | Default | Compiled | Compiled / default | Default / compiled allocations |
| --- | ---: | ---: | ---: | ---: |
| Direct | 2,414 | 748 | 0.310 / 0.312 | 925 / 2,286 |
| Compact | 2,414 | 845 | 0.349 / 0.352 | 925 / 1,042 |
| Storage report | 2,395 | 2,771 | 1.155 / 1.160 | 925 / 1,004 |
| Checkpoint | 2,695 | 3,050 | 1.133 / 1.134 | 2,424 / 2,503 |

Direct compiled searches took 69% less time. Requesting the storage
report or checkpoint made the compiled search 15.70% or 13.16%
slower than the corresponding default search (all three p < 0.001).
These paths use [managed frames](../../boundary_blocks.go) for the
groups. The compiled child runs its generated blocks even when the
typed search is unavailable.

Separate CPU profiles over 2,500 iterations of each benchmark put
2.93 s in `Executor.run` under `Explore` for compiled storage reporting
against 2.07 s for the default. Freezing took 2.29 s against 2.36 s.
With a checkpoint the corresponding times were 2.91 s against
2.55 s for execution and 2.33 s against 2.06 s for freezing.
`frameOps.CallNext` accounted for 0.94 and 0.95 s respectively in
the compiled child, including the synchronization operations
themselves. Profile call dispatch and the underlying operations
separately before attributing the difference to either one.

The [77 memory samples](row-memory.csv) measure a fresh machine and
one search in each process after loading the package. Columns give
the median additional Go heap bytes with automatic collection disabled,
the change from the same starting point after a forced collection
with the machine and options still live, and the process high-water
RSS in KiB. RSS includes loading the package and the executable
pages touched by the test. It excludes the parent and the Go build.
The checkpoint benchmark completes one campaign without serialization.

| Runner | Search | Additional B | Live B | Peak KiB |
| --- | --- | ---: | ---: | ---: |
| Compiled | Direct | 608,280 | 90,200 | 43,132 |
| Compiled | Compact | 479,144 | 254,008 | 42,352 |
| Compiled | Storage report | 239,912 | 162,560 | 42,584 |
| Compiled | Checkpoint | 391,840 | 255,832 | 43,116 |
| Default | Direct | 297,864 | 155,840 | 37,176 |
| Default | Storage report | 297,880 | 155,776 | 37,924 |
| Default | Checkpoint | 449,792 | 249,032 | 36,840 |

The first direct search still allocates a map of full snapshots.
The compact search keeps its workspace, accounting for about 164 kB
more live heap. Both processes pay for loading a package. The compiled
test also binds managed frames for the groups. The RSS difference
between runners exceeds the difference in search heap usage.

To reproduce on linux/amd64, apply [the memory instrumentation](row-memory.patch)
with `git apply --unidiff-zero` at `27c873c0`. Use `GOMAXPROCS=1`
and build `go test -c` in `examples/rowbuffer`. Run each selection
in its own process 11 times with `-test.run='^$' -test.benchtime=1x`
and e.g. `-test.bench='^BenchmarkTransferFirst$/^direct$'`. Substitute
`Model` for `First` for the default runner. Use the lowercase search
names `direct`, `compact`, `storage` and `checkpoint`. Keep the GC
instrumentation out of timing runs.

### Row-buffer searches with shared bindings

The [before and after comparison](row-bindings.csv) ran the generated
children at `40710714` and `92cea65c` directly, alternating their order
for 20 pairs after a warmup. The [first-search procedure](#first-row-buffer-search-and-peak-memory)
and graph checks are unchanged. Each storage search fell from 2,813
to 2,676 µs and each checkpoint search from 3,063 to 2,981 µs
(both p < 0.001). Both saved 255 allocations and about 43 kB per
search. See [retained memory](#memory-retained-by-function-layouts-and-frame-bindings)
for the cost of the cache.

The [second series](row-layouts.csv) compares both runners at
`92cea65c` through the original benchmark entry points. The compiled
runner uses 41 fewer allocations on both public ID searches. Each
still spends more time than the default model. Ratios give the paired
median and upper 95% bound. The compact search uses the direct
default as its baseline.

| Search | Default µs | Compiled µs | Compiled / default | Default / compiled allocations |
| --- | ---: | ---: | ---: | ---: |
| Direct | 2,393 | 695 | 0.290 / 0.291 | 791 / 2,031 |
| Compact | 2,393 | 786 | 0.327 / 0.330 | 791 / 787 |
| Storage report | 2,378 | 2,676 | 1.124 / 1.130 | 790 / 749 |
| Checkpoint | 2,666 | 2,985 | 1.116 / 1.122 | 2,289 / 2,248 |

CPU profiles of 2,500 storage searches per binary placed 2.81 s
in `Executor.run` for the compiled child and 2.26 s for the default.
Freezing snapshots took 2.38 s and 2.02 s respectively. The compiled
`frameOps.CallNext` accumulated 1.03 s including 0.82 s in
`Executor.operate`. The latter took 0.81 s in the default. The
underlying operations account for most of the call time in both
runners. Separate shortcuts for one-argument calls and binary
instructions each saved less than 2% in short trials. Neither is
in the measured revision.

### Row-buffer searches with saved continuations

The [120 child measurements](row-continuations.csv) compare generated
storage and checkpoint searches at `8572169f` (before), `2f1c1645`
(actor) and `c3b00585` (entry). The run alternated that order with
its reverse for 20 rounds after a warmup. Each benchmark ran for
100 ms on CPUs 0–7. Every search checked 1,387 states, 4,332 steps
and 2,946 runs. Medians in µs use the children directly.

| Search | Before | Reuse the saved continuation | Also inline the entry check | Final / before |
| --- | ---: | ---: | ---: | ---: |
| Storage report | 2,686 | 2,530 | 2,494 | 0.927 / 0.929 |
| Checkpoint | 2,982 | 2,829 | 2,775 | 0.931 / 0.934 |

Both changes together cut median times by 7.17% and 6.93% respectively
(benchstat, both p < 0.001). Allocations stayed at 749 and 2,248.
The final searches used about 175 and 145 extra bytes respectively.

The [140 first-search measurements](row-entry.csv) use the original
benchmark entry points at `c3b00585`. The default model shares the
continuation cache. Ratios compare each compiled search with its
default counterpart in the same round, using the direct baseline
for compact search. The last column gives the paired median and
one-sided 95% upper bound.

| Search | Default µs | Compiled µs | Compiled / default |
| --- | ---: | ---: | ---: |
| Direct | 2,271 | 693 | 0.304 / 0.307 |
| Compact | 2,271 | 791 | 0.348 / 0.350 |
| Storage report | 2,262 | 2,494 | 1.105 / 1.109 |
| Checkpoint | 2,571 | 2,793 | 1.087 / 1.091 |

Both searches that expose stable IDs still miss the timing targets.
Each used 41 fewer allocations than the default. CPU profiles over
2,500 storage searches found 2.66 s in `Executor.run` for the
compiled child and 2.14 s for the default. Snapshot freezing took
1.93 s and 1.85 s, including 0.48 s and 0.43 s in `program.save`.
The larger remaining difference is in actor execution. The compiled
`frameOps.CallNext` accumulated 0.97 s including 0.75 s in
`Executor.operate`.

### First searches with typed mutex groups

The [80 child measurements](row-groups.csv) compare generated
row-buffer searches with managed IDs at `c9a75f70` and typed IDs
at `8c152789`. Run the generated test binaries from the row-buffer
directory with `-test.run=^$`, `-test.benchmem`,
`-test.bench=^BenchmarkTransferFirst$/^(storage|checkpoint)$`
and `-test.benchtime=100ms`. Use eight Go processors on CPUs 0–7.
After a warmup, alternate the order for 20 pairs, before first
on odd rounds. Times are medians in µs. Ratios give the paired
median and one-sided upper 95% bound.

| Search | Before | Typed IDs | Typed / before | Allocations before / typed |
| --- | ---: | ---: | ---: | ---: |
| Storage report | 2,526 | 913 | 0.361 / 0.362 | 749 / 109 |
| Checkpoint | 2,815 | 1,226 | 0.435 / 0.438 | 2,248 / 1,609 |

Median times fell by 63.86% and 56.45% respectively (benchstat,
both p < 0.001). Storage reporting now allocates 463,245 bytes per
search, up from 196,463. Checkpoints use 615,488 bytes, up from
348,756. See the [live memory measurements](#memory-for-typed-mutex-groups).

The [140 first-search measurements](row-group-searches.csv) repeat
the [public entry point comparison](#first-row-buffer-search-and-peak-memory)
at `8c152789`. All four searches met both timing targets against
the default model. Each checked 1,387 states, 4,332 steps and 2,946
runs. The saved plan explores a [different graph](#row-buffer-scheduling).

| Search | Default µs | Compiled µs | Compiled / default | Default / compiled allocations |
| --- | ---: | ---: | ---: | ---: |
| Direct | 2,254 | 644 | 0.284 / 0.289 | 791 / 1,473 |
| Compact | 2,254 | 738 | 0.328 / 0.329 | 791 / 229 |
| Storage report | 2,235 | 927 | 0.414 / 0.415 | 790 / 109 |
| Checkpoint | 2,542 | 1,221 | 0.480 / 0.484 | 2,289 / 1,609 |

The first direct search still allocates a large map key per visited
snapshot. [Visited storage](../../visited.go) uses an ordinary map
until the caller supplies a size hint or the machine has a previous
state count. In an allocation profile of 1,000 first direct searches,
`traversal.claim` accounted for 92.5% of sampled objects. This is
separate from the public ID table.

CPU profiles of 2,500 storage searches per child put 6.07 s
under `Explore` before the change, including 2.45 s executing
actors and 2.22 s freezing snapshots. The typed child spent
2.45 s under `Explore`, including 0.79 s saving snapshots and
0.61 s loading them. The allocation profile attributed 96.8% of
sampled bytes to `wideSnapshots.intern`. Investigate the size
of each snapshot and index growth before tuning actor dispatch
for this workload.

### Memory for typed mutex groups

The [row-buffer test](../../examples/rowbuffer/transfer_test.go) checks the
typed and managed machines in both directions. All 1,388 snapshots
including the initial state agree on offers, successors, merges,
equivalent states and representative actors. Moving the condition
wait bits with each frame lets the compiler sort two groups without
binding a second machine to supply the public state IDs.

The [121 samples](row-group-memory.csv) repeat the [first-search
memory procedure](#first-row-buffer-search-and-peak-memory) with the
same instrumentation at `c9a75f70` (before) and `8c152789` (groups).
Each row gives medians from 11 processes. The default model uses
`8c152789`. The peak includes package loading. Each run checked
1,387 reached states, 4,332 steps and 2,946 runs.

| Runner | Search | Additional B | Live B | Peak KiB |
| --- | --- | ---: | ---: | ---: |
| Before | Direct | 565,144 | 56,064 | 43,140 |
| Groups | Direct | 485,080 | 4,560 | 40,948 |
| Before | Compact | 436,072 | 219,920 | 42,480 |
| Groups | Compact | 355,992 | 168,400 | 40,948 |
| Before | Storage report | 196,920 | 128,520 | 42,680 |
| Groups | Storage report | 463,216 | 419,088 | 41,076 |
| Before | Checkpoint | 348,864 | 221,840 | 42,936 |
| Groups | Checkpoint | 615,544 | 512,752 | 41,140 |
| Model | Direct | 293,312 | 152,200 | 38,440 |
| Model | Storage report | 293,472 | 152,264 | 39,912 |
| Model | Checkpoint | 445,464 | 245,648 | 39,144 |

Direct and compact searches retained 51,504 and 51,520 fewer bytes.
The [ID table](../../boundary_ids.go) keeps one full snapshot per
state in pages, plus a hash and ID. It checks full equality even
on a hash collision. Storage reporting and checkpointing now retain
about 291 kB more than the managed implementation on this graph.
The process peak fell in all four comparisons. Use the live heap
figures when estimating the cost of keeping several machines alive.

### Paged snapshots on the first search

A first direct search does not know the state count. For snapshots
larger than 128 bytes, the [visited set](../../visited.go) fills pages
and grows an index of four-byte fingerprints and four-byte IDs. A hit
requires equality of the complete snapshot. Only the count survives
the search. The [public ID view](../../boundary_ids.go) keeps its
own pages across searches so earlier IDs remain valid. A fingerprint
replaces an eight-byte hash in the storage estimate and `MaxBytes`.

The [120 child measurements](paged-children.csv) compare `73bc92b9`
and `a8a9e023` with the [typed group procedure](#first-searches-with-typed-mutex-groups),
including `direct` in the subbenchmark filter. Times are medians in
µs. Ratios give the paired median and upper 95% bound for 20 pairs.
All 120 searches checked 1,387 reached states, 4,332 steps and 2,946
runs per iteration.

| Search | Before | Pages | Pages / before | Allocations before / pages |
| --- | ---: | ---: | ---: | ---: |
| Direct | 643 | 521 | 0.811 / 0.820 | 1,473 / 103 |
| Storage report | 925 | 857 | 0.930 / 0.933 | 109 / 96 |
| Checkpoint | 1,213 | 1,151 | 0.947 / 0.955 | 1,609 / 1,596 |

Benchstat measured median time reductions of 18.97%, 7.31% and
5.07% (all p < 0.001). Direct search allocated 422,701 bytes, down
from 485,106. Reports and checkpoints saved about 42 kB each.

The [140 public entry point samples](paged-searches.csv) repeat
the [first-search comparison](#first-row-buffer-search-and-peak-memory)
at `a8a9e023`. The reference for compact is the direct model search.

| Search | Default µs | Compiled µs | Compiled / default |
| --- | ---: | ---: | ---: |
| Direct | 2,276 | 524 | 0.230 / 0.232 |
| Compact | 2,276 | 748 | 0.329 / 0.331 |
| Storage report | 2,247 | 862 | 0.384 / 0.387 |
| Checkpoint | 2,536 | 1,153 | 0.455 / 0.457 |

Profiles of 2,500 first direct searches put 1.19 s under
`traversal.claim` before the change and 0.68 s after. Map insertion
alone previously took 0.42 s. In the new allocation profile,
`snapshotPages.claim` accounted for 90.1% of sampled bytes directly,
plus 7.3% growing the index. The Go 1.27.5 compiler inlined the
page lookup on fingerprint matches and public ID loads.

The [121 memory samples](paged-memory.csv) repeat the [live heap
procedure](#first-row-buffer-search-and-peak-memory) with 11 fresh
processes per row. The public ID view retained 20,560 fewer bytes
in each comparison. It still retained about 246 kB more than the
default model. The process peaks include package loading and rose
by 80–576 KiB for the compiled searches in this run.

| Runner | Search | Additional B | Live B | Peak KiB |
| --- | --- | ---: | ---: | ---: |
| Before | Direct | 485,080 | 4,560 | 39,076 |
| Pages | Direct | 422,680 | 4,544 | 39,528 |
| Before | Compact | 355,992 | 168,400 | 39,040 |
| Pages | Compact | 355,976 | 168,384 | 39,524 |
| Before | Storage report | 463,216 | 419,088 | 38,984 |
| Pages | Storage report | 421,448 | 398,528 | 39,560 |
| Before | Checkpoint | 615,544 | 512,752 | 39,248 |
| Pages | Checkpoint | 573,776 | 492,192 | 39,328 |
| Model | Direct | 293,344 | 152,232 | 37,216 |
| Model | Storage report | 293,488 | 152,296 | 38,048 |
| Model | Checkpoint | 445,384 | 245,552 | 37,564 |

A separate prototype interned shared fields and actor frames
independently and used pairs of IDs as keys. In ten storage pairs
it cut allocated bytes by 52% but took 25% longer than `73bc92b9`.
The measured revision keeps one complete snapshot per state.

### Profiles and exits

Separate two-second PageHits CPU profiles placed 11.2% of default
samples under runFrames and 23.5% under snapshot freezing. In the
general build 25.6% fell under executeStudy and 16.1% under freezing.
These are cumulative CPU shares including GC and runtime work.
Eliminating the dispatch loop alone cannot explain a roughly eightfold
gap. Allocation profiles attributed about 67% of default allocated
bytes directly to advanceWith and 22% to push. In the fixed build 99%
went to traversal storage. Escape analysis reported nonescaping pc,
register and literal arguments in all four generated register
functions. Deferred panic accounting inhibited inlining. The Go bounds
check diagnostic reported 21 checks in the generated blocks file.

The diagnostic overlay (revision `b884ccc1`) records
the original opcode before binding. These are counts after the two
region changes, outside timed builds. Each search observed zero budget
fallbacks and zero transition lookup hits. The calibration varies loop
trips from zero through a recovered bounds fault.

| Workload | Block / region ops | Register / SSA ops | Compiled | Entries | Ops per entry | Most frequent exit classes |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| PageHits | 14012 / 0 | 4488 / 3924 | 62.5% | 3924 | 3.6 | return 3924 |
| Latency | 1962 / 26112 | 8328 / 4956 | 67.9% | 3975 | 7.1 | return 2994, index address 981 |
| JobResult | 96 / 67 | 66 / 65 | 55.4% | 66 | 2.5 | return 39, allocation 7, extract 7 |
| Stream | 18 / 126 | 65 / 48 | 56.0% | 37 | 3.9 | return 34, send 3 |
| Row buffer | 0 / 95190 | 14578 / 1662 | 85.4% | 10316 | 9.2 | modeled call 7868, return 808, defer 582 |
| Transfer | 0 / 306 | 62 / 83 | 67.8% | 62 | 4.9 | modeled call 24, defer 12, direct call 8 |
| Sparse heap | 0 / 166 | 1 / 35 | 82.2% | 21 | 7.9 | allocation 10, store 5, unary 5 |

## Loop trials

These trials measured changes to the region overlay. See the
[fixed emitter results](control.md#search-cost) for the later runs.
Each actor executes 2,048 iterations in a two-step search. For the
nested loop use 256 passes over eight elements. The first two changes
are on the branch. Apply either optional patch separately to repeat
the other trials. No loop comparison changed the allocation count.

| Candidate and primary workload | Before µs | After µs | Decision |
| --- | ---: | ---: | --- |
| Narrow integer operations | 25.44 | 3.89 | Keep. One entry replaces 2,049. |
| Pointer to array | 36.22 | 24.95 | Keep. One entry replaces 2,049. |
| [Live registers](live.patch), helper loop | 65.98 | 66.04 | Drop. No improvement on the primary case. |
| [One direct leaf](leaf.patch), helper loop | 65.98 | 4.86 | Investigate further. One entry replaces 4,097. |

The three large changes had benchstat p < 0.001. The slice control
slowed 0.56% (p = 0.040). Word and nested loops showed no significant
change in the first comparison. The general compiled helper loop took
463 µs, versus 76 µs with default dispatch.

The liveness patch emits per-entry loads and per-exit stores from
the SSA live sets. It reduced nested loop time by 7% and grew the
fixture from 32,254 to 45,190 bytes. An unused result initially made
the generated package fail to build. The retained patch handles it.
The leaf patch grew the fixture to 33,077 bytes. It recognizes only
a non-faulting int multiply and add with constant right operands. It
leaves ordinary dispatch available near limits, when tracing and during
synchronization. The caller charges the call, both operations and
the return. Both patches passed the boundary fixture with 95 budgets
at each of three call depths, phi swaps, a conditional write and a
recovered panic. This does not establish arbitrary call inlining.

## Build and batch costs

A prebuilt schedtest running explore on TestGenerated in examples/race
took 5.62 s with an empty Go build cache and 353 ms warm without
regions. With -compiled it took 5.91 s cold and 441 ms warm. Warm
times are medians of three invocations. In the last compiled run model
setup took 91 ms, the first model search 1.76 ms and the plan search
0.34 ms. The command also runs replay and checks. PageHits regions
alone had no measured break-even against default execution.

In the baseline harness, PageHits region generation took 62 ms for
3,627 bytes. Test builds with a populated dependency cache took 628 ms
for default, 629 ms for regions, 2,072 ms for general and 705 ms for
fixed. Binary sizes were 22.59, 22.60, 22.88 and 22.99 MB. The direct
emitter can write the 2,489-byte fixed fixture in about 0.27 ms
**after loading SSA**. These individual builds depend on cache order.
They exclude the harness's common discovery pass.

Using just the observed 77 ms extra fixed build cost and 1.35 ms saved
per PageHits search predicts about 58 searches to amortize the build.
A separate batch of 100 searches including process startup and setup
took 280 ms default, 321 ms general, 34 ms fixed and 33 ms saved plan.
The leaf trial took 102 ms for 5,000 searches versus 431 ms without
the patch. The paired test builds were 440 and 441 ms respectively.
These batches use already built binaries and are medians of three.
The setup estimate does not include a production wrapper or a cold
fixed build. The general prototype has no break-even on these inputs.

### Building the row-buffer tests

Use [the timing patch](build-cost.patch) in a disposable archive of
`f9a48f8b` with `git apply --unidiff-zero`. It instruments
`Run` and the [row-buffer tests](../../examples/rowbuffer/buffer_sched_test.go).
It also enables a fixture-specific experiment that selects roots by
their source positions. Only use this patch with the commands below.
Production builds still consider every setup in the package.

The old import scan considered every same-module package containing
a function with a first parameter of type `*Scenario`. This included
schedtest itself because of helpers such as `InferLanes` and `Scratch`.
The [new scan](../../boundary_imports.go) checks the declared
signature even when the dependency has only export data. It keeps
ordinary setups, case inputs and both linear forms. The runtime
already rejects a named generic setup before lookup.

The experiment compares three builds. The previous scan loads
schedtest again as a root. The current package build generates all
three local setups, including the unused `transferFixed`. The selection
experiment generates just `Transfer` for one test or its repetitions
and both `Transfer` and `Interruptible` for the whole package.

Median command times in ms for five trials with the Go build cache
populated. Miss and hit refer to schedtest's child binary cache.
All commands disabled test result caching.

| Selection | Previous miss | Package miss | Selected miss | Package hit | Selected hit |
| --- | ---: | ---: | ---: | ---: | ---: |
| TestTransfer | 1,041 | 557 | 540 | 207 | 206 |
| TestTransfer five times | | 598 | 577 | 246 | 245 |
| Whole package | | 893 | 882 | 536 | 535 |

On the single test, the median time spent checking and loading
imported setups went from 465 ms to 0.018 ms. The package now
produces 102,783 bytes of generated source in four files. The
selected build produces 58,290 bytes in two. Restricting generation
saved 16 ms on a miss and 1 ms on a hit in this fixture. Those
differences are small compared with the improvement from filtering
imports. Keep package-wide generation until a larger package shows
a benefit worth the selection analysis and extra cache entries.

| TestTransfer phase, ms | Package miss | Selected miss | Package hit |
| --- | ---: | ---: | ---: |
| Validate inputs and read cache | 32.7 | 31.4 | 45.4 |
| List and load local source | 55.3 | 55.0 | |
| Generate local registrations | 15.5 | 7.4 | |
| Build child with Go | 246.6 | 239.6 | |
| Recheck and publish | 42.2 | 42.3 | |
| Launch and exit | 1.62 | 1.60 | 1.27 |
| Set up machine | 0.030 | 0.031 | 0.011 |
| Search with copies and audited rollback | 5.05 | 5.09 | 5.01 |

The outer Go command and parent startup contribute to wall
time. Phase medians exclude that work. One additional run per
layout with both caches empty took 8.60 s for the previous scan,
7.94 s for the package and 7.65 s for the selected setup. These
single cold observations include building dependencies. They
are too noisy to predict a cold build speedup.

The default model cannot run the compact search in TestTransfer.
For the break-even estimate, the copy comparison ends after the
first full search in both binaries. All runs completed with 1,387
states, 4,332 steps and 2,946 runs. The median wall times were
214.9 ms for the model, 558.4 ms for a compiled miss and 202.6 ms
for a hit. Search alone took 6.129 ms for the model and 1.090 ms
for the compiled miss. Adding one to the wall-time difference
divided by the per-search saving predicts about 70 searches to
recover the miss cost in one process.

In [measured batches](rowbuffer-batch.csv), the two command times
were within 1 ms around **80 searches**. Both backends spent less
time per search in a batch than on the first search. Each command
compiled the machine once and reused it, with a fresh child cache
for each compiled command. For each batch size, warm up once per
layout, then alternate the order for five trials with
`GOMEMLIMIT=4GiB`. Inside the patch's `STUDY_COPY` branch, repeat
`m.Search(t, st.Options{})` for the remaining searches and require
the same stats as the first. These times apply to this fixture
and build environment.

| Searches | Model wall time | Compiled wall time on miss |
| ---: | ---: | ---: |
| 70 | 565.6 ms | 600.4 ms |
| 80 | 606.9 ms | 606.1 ms |
| 100 | 711.6 ms | 624.1 ms |

The import change passed the 107 declared selections and all 210
workflows. The workflow inventory matched the previous revision
byte for byte. Focused race, crosscheck and 386 runs included
imported scenarios and aliases.

Run `go test -v -count=1 -run '^TestTransfer$' ./examples/rowbuffer`
for one selection. Change to `-count=5` for five or omit `-run` for
the full package at count one. The [raw observations](rowbuffer-build.csv)
use `GOMAXPROCS=8` on CPUs 0 through 7. Use a separate empty absolute
`SCHEDTEST_SSA_CACHE` directory per selection, layout and trial.
Repeat the same command with the same directory for the cache hit.
The parent validates the disk cache once per invocation and reuses
the binary in memory for subsequent children.

Set `STUDY_LAYOUT` to `previous`, `package` or `selected`. Use the
previous layout only for the single TestTransfer selection. For the
three extra cold observations use a fresh `GOCACHE` as well. Set
`STUDY_ALL=1` only for full-package runs. For the separate copy
comparison, set `STUDY_COPY=1` and run one selection with `model`,
`package` and `selected`. Reverse layout order on even trials.
Check the top-level passes and every search's states, steps, runs and
completion flag. The child time includes callback execution. Launch
is the remainder after subtracting the callback, including process
shutdown. Binary time includes validation, generation, compilation
and staging. Publication includes a second input check.

## Managed frame coverage

The [frame survey](../../compiled_coverage_test.go) uses the same
source filters as the two fixed-layout surveys. It collects the
reachable operations for both memory modes, then builds all [3,347
distinct block shapes](#ending-managed-blocks-at-changes-of-control) in one binary with the legacy dispatchers
disabled. Each compiled block takes its operands from the current
machine. The reference compiler refuses one additional ordinary
setup after analysis because of [ambiguous operand order](../../internal/modeltest/operand_order_test.go).

| Setup parameters | Selected | Passed analysis | Passed frame lowering |
| --- | ---: | ---: | ---: |
| Scenario | 1,140 | 1,013 | 1,012 |
| Scenario and one argument | 174 | 169 | 169 |

Each row counts source declarations and literals. A successful build
says nothing about whether a particular input is valid, whether the
caller can identify the setup unambiguously or whether a search gives
the same answer. The second row includes two-argument history setups.

The [differential fixture](../../internal/ssac/testdata/boundary/frames_test.go)
compares all trace choices from the reference and compiled binaries.
It also checks an incorrect sequential specification result between
two correct runs. [Package checks](../../compiled_package_test.go)
run the original tests with the compiler choosing the layout.

On Go 1.27.5, linux/amd64, the guarded package passed all 185
selections. Of those, 98 completed normally, 61 checked an expected
violation, 20 checked a rejection and six exercised a model limit.
All 25 selections repeated in the reference binary agreed. A separate
binary passed 28 tests with fixed factories absent, including all 46
[litmus cases](../../internal/modeltest/litmus_test.go). These suites
overlap. Their counts cannot be added.

Run both surveys from the repository root.

```sh
SCHEDTEST_STUDY_PACKAGE=1 go test -timeout 25m -count=1 -v \
  -run '^TestCompiled(FrameCoverage|FixedPackage|ModelConfigurations)$' .
go test -count=1 -run '^TestRun(Frames|Reference|Initializers)$' .
```

For a wider audit, keep the exact generated binary under a new name on
the same filesystem as the Go test temp directory. Run it from the
package directory. This deliberately runs tests that require source
variants absent from this binary. Use the [split audit](#declaring-the-variants-used-by-a-test)
to test those variants too.

```sh
out=$(mktemp -d)
SCHEDTEST_STUDY_PACKAGE=1 SCHEDTEST_STUDY_PACKAGE_BINARY="$out/model.test" \
  go test -timeout 25m -count=1 -run '^TestCompiledFixedPackage$' .
(cd internal/modeltest && "$out/model.test" -test.v -test.timeout=15m \
  -test.skip='^Test(GoStdlib|GoCorpus|XSyncCorpus)$') >"$out/audit.log" 2>&1
```

### What still differs

The audit excludes the [corpus drivers](#coverage-and-integration),
which build their own binaries. A fuzz target counts as passing when all its seeds pass.

| Mixed package build | Top-level tests passed | Fuzz targets passed |
| --- | ---: | ---: |
| Initial run | 647 / 769 | 6 / 7 |
| After fixing the 16 layout differences | 665 / 771 | 6 / 7 |
| After selecting the backend in model tests | 678 / 771 | 7 / 7 |

The second build (`32dfdad2`) passes all 16 previous differences in
wait graphs, reductions, native projection and named format operands,
plus two new tests. The managed and fixed format tests now require
the same text as native Go. The third build selects the interpreter in
ordinary tests and compiled SSA in the guarded child. Explicit requests
for the interpreter still fail in a compiled child.

All 93 remaining tests reported at least one undeclared variant.
Six tests that previously stopped at the explicit interpreter request
now reach a replacement. The package binary includes only a few
preselected edits. The runs below supply the other declarations.

### Declaring the variants used by a test

The [variant study](../../compiled_declared_variants_test.go) records
the source settings and setup locations during a reference run.
It builds registrations for the observed local sites and variants,
includes the named setups of imported dependencies for the import
groups and reruns the tests with legacy dispatch disabled. The reference run supplies no inputs,
schedules or expected results to the compiled runner. This is a
separate test of the compiler. Ordinary tests still declare variants
before the callback runs.

| Group | Tests | Calls | Source variants |
| --- | ---: | ---: | ---: |
| Replacements and sentinels | 34 | 214 | 53 |
| Overlays and contracts | 30 | 185 | 149 |
| Reference comparisons | 20 and one fuzz target | 105 | 7 |
| Moved declarations | 2 | 10 | 7 |
| Imported setups and globals | 8 | 32 | 32 |
| Imported snapshots | 7 | 311 | 293 |
| Imported locks and waits | 4 | 192 | 192 |
| Imported start conditions | 1 | 208 | 208 |

The first group covers 44 sites, including native panic identity,
replacements through interfaces, sentinels and a case input whose
caller clears its configuration before replay. The second covers 37
sites. It also checks the edited line of a failing step. The reference
group exercises 21 sites across both backend selections. It also
passed with `CGO_ENABLED=0 GOARCH=386` on Linux. For moved
declarations the interpreter requires the original line. The compiled
test checks the first actor on a successful match and requires
rejection when the owner cannot be identified safely.

These groups passed in both binaries. They cover all 93 names absent
from the passing set in the mixed run, plus 13 of the tests that passed
there and one fuzz target. Across builds the audit covers **771 tests
and seven fuzz targets**. It does not measure a single package binary
containing every source edit.

Run the split audit with the command below. The package study lists the
tests in the generated binary, checks for duplicate or missing group
entries, then runs the remaining 665 tests and six fuzz targets. The
declared groups can run in parallel. Each group checks for skipped or
missing tests. A new test runs in the main binary by default.

```sh
SCHEDTEST_STUDY_PACKAGE=all go test -parallel 4 -timeout 45m -count=1 -v \
  -run '^TestCompiled(FixedPackage|Declared)$' .
```

### Compiled-only package audit

On Go 1.27.5 for linux/amd64, the [compiled-only build](boundary.md#compiled-only-builds)
passed 2,124 top-level tests, examples and fuzz seed groups across 27
packages. Three more packages had no tests. The audit used the matching
Go release's test tree because the installed toolchain omitted it.

| Selection | Passed | Skipped |
| --- | ---: | ---: |
| Root, excluding names starting with TestCompiled or TestFixed | 621 | 0 |
| Root, TestCompiled and TestFixed | 188 | 11 |
| internal/modeltest | 781 | 0 |
| Other packages | 534 | 1 |

The root ran in separate groups. Six processes split the exact list of
research tests from `go test -list`. Together with the other root tests,
the results covered all 820 listed names once each. The model suite
used one compiled binary for 774 tests and seven fuzz seed groups.
Its first run with only the default setup registrations passed 684,
rejected 96 undeclared source variants and skipped the missing Go tree.
Declaring the fixtures let the same tests run with their original
assertions, including negative tests.

The 11 root skips require explicit study settings. The separate
[corpus and workflow checks](#coverage-and-integration) matched their
pinned inventories. The CLI flag survey skips when `go test -h` omits
the list of flags. The two race runs covered 68 ordinary and 19
compiled-only selections. These counts describe the migration runs,
including reruns of affected groups as fixes landed. The agreement
fuzzer subsequently passed both seeds with a separate native comparison
for compiled SSA before any plan generation.

At `4b9580ea` the tag excluded interpreter dispatch and legacy
registrations in the selected packages. Some subprocesses still built
older runners, including those for the mixed-package CLI tests.

### Checking the CLI and independent references

The CLI now runs [mixed packages](../../cmd/schedtest/main_test.go)
through the same callbacks as plain Go. Its overlay preserves Go source
replacements and deletions when adding native gates. Moving the old
plan overlay into compiler tests cut the unstripped CLI from 11,882,844
to 9,299,136 bytes between `e9b93d0a` and `2c6fb702` on linux/amd64
with Go 1.27.5 and `go build -buildvcs=false`. This comparison predates
the [child profile merger](../../cmd/schedtest/profile_test.go).

The [atomic](../../internal/ssac/testdata/fixed/atomicplan.txt),
[lane](../../internal/ssac/testdata/fixed/laneplan.txt) and
[mutex](../../internal/ssac/testdata/fixed/mutexplan.txt) graph tests
now check eight setups against handwritten machines. The
[pinned checkout](implementation.md#pinned-comparison) passed the
original compiler, generator, CLI, graph and agreement tests. Five
benchmark builds also matched the historical plans on states, steps
and paths. These counts check the work done. They leave the paired
timing requirement open.

The [agreement fuzzer](../../internal/modeltest/agreement_test.go)
compares native Go with optimized, full-copy and comparison searches
in a compiled-only child. Each actor has four choices in sequence,
including entry. Comparing the complete choices distinguishes 70
interleavings where filtering out entry left 20. The last label of
each actor includes the value it wrote. Each input also checks for
a lost update and a blocked receive.

The follow-up runs used Go 1.27.5 on linux/amd64. The root ran in
eight disjoint groups. Affected groups ran again as changes landed.
Counts below are top-level names, including fuzz targets.

| Selection | Passed | Skipped |
| --- | ---: | ---: |
| Race and crosscheck, root | 813 | 11 |
| Race and crosscheck, internal/modeltest | 751 | 30 |
| Race and crosscheck, examples | 49 | 0 |
| Crosscheck without race, the 30 model skips | 30 | 0 |
| Compiled-only crosscheck, internal/modeltest | 781 | 0 |
| Race, CLI, compiler and source loader | 241 | 1 |

Both full model runs passed 320 Go regression programs. The root
skips require study settings. With `SCHEDTEST_STUDY_ALLOCS=1`, all
24 transition and 80 frame measurements reported zero allocations
per pass. This excludes setup and search storage. The CLI skip is
the flag survey described above. On linux/386 the selected width
and overflow checks passed 14 ordinary and 10 compiled-only tests.
Both runs skipped the same two overflow cases whose requested sizes
fit on that target.

## Coverage and integration

The [production compiler study](../../compiled_workflows_test.go) uses
Go 1.27.5 on linux/amd64. The corpus drivers run the original tests
with native Go before adding model tests. They then run the interpreter
and a guarded `RunWithVariants` child separately. The child traps
legacy dispatch. Every model pass requires a complete search with
at least one run. The [pinned inventories](go1.27.5-linux-amd64/)
identify individual tests by package and fixture.

| Selection | Native passes | Interpreter passes | Compiled passes | Rejected by both | Model limits in both |
| --- | ---: | ---: | ---: | ---: | ---: |
| [Go regression programs](go1.27.5-linux-amd64/TestGoCorpus.json) | 320 | 320 | 320 | 0 | 0 |
| [Standard library](go1.27.5-linux-amd64/TestGoStdlib.json) | 346 | 302 | 302 | 43 | 1 |
| [x/sync v0.25.0](go1.27.5-linux-amd64/TestXSyncCorpus.json) | 9 | 9 | 9 | 0 | 0 |

The Go regression source came from the matching go1.27.5.src.tar.gz
in Oak's Nix store. [standaloneGoTest](../../internal/modeltest/gocorpus_test.go)
selects standalone run tests without imports, expected output or
goroutines. [TestGoStdlib](../../internal/modeltest/gostdlib_test.go)
selects test functions and the compiler testdata. The 44 skips
include 43 rejections and a model allocation limit in
`slices.TestRepeat`. The two model runs must agree on each skip
category. The full inventory records the compiled diagnostic.
Neither selection represents the full Go tree.

[TestXSyncCorpus](../../internal/modeltest/xsynccorpus_test.go) extracts
nine upstream tests from two external packages in the module selected
by the test build. Three errgroup tests cover the zero value, goroutine
results, first error and cancellation cause. Six semaphore tests check
invalid sizes, weights and releases, zero capacity, admission and a
blocked acquisition racing cancellation. For the five tests that call
`t.Parallel`, only the model runs replace that call with a no-op.
The test's own goroutines still run. The selection excludes stress,
starvation and wall-clock tests, including the 42-worker admission
test. It gives no evidence for other external packages.

The [workflow inventory](go1.27.5-linux-amd64/workflows.json) covers
**211 top-level tests and 62 subtests**. The declared variant study
compares all 268 passing names in the reference and guarded model
executables, including 206 top-level tests. The other five tests use
the examples' own assertions in guarded `Run` children. These
checks include expected rejections and native-only behavior.

The earlier prototype counted 260 results including subtests. The
current selection includes the seeded checkpoint and the row buffer's
[serialized checkpoint](../../examples/rowbuffer/transfer_test.go). The race example's
`TestReplayPrefix` covers the prefix formerly checked through plan
registration. [TestConfiguredReplay](../../examples/race/race_test.go)
checks each of six scheduled steps from a saved state against direct
calls to `Resume`.

### How many setups can use typed snapshots?

At `2c5ea87f` the compiler emitted **248 of 1,011** analyzed setups.
The full survey at `866bde08` built 246 individually. Repeating
analysis and emission at the same 1,138 source locations retained
all 246 and added two [litmus tests](../../internal/modeltest/litmus_test.go)
that check a channel before close. The follow-up built all 24 accepted
examples and all 14 accepted litmus setups individually. The other
210 accepted modeltest setups built together with those 14 in the
[guarded package](boundary.md#progress-coverage-and-scripts).
The remaining 763 analyzed setups still fail during emission.

At `5c1bfb11` the same survey built **239 of 1,011** analyzed setups.
Two more tests load a condition's locker. Two more run waiters with
an RWMutex or its reader locker. The [counter migration](../../examples/basic/counter_test.go)
moved its literal from column 21 to column 11 on line 26. The setup
body is unchanged and the new site builds. No earlier success was lost.

The [fixed emitter survey](../../compiled_coverage_test.go) built
**235 of 1,011** setups at `11a74648` that passed default model analysis on linux/amd64.
The table above measures the general emitter with its existing runtime.
The fixed path has much narrower coverage.

| Source | Selected setups | Passed analysis | Built with fixed storage |
| --- | ---: | ---: | ---: |
| Examples | 28 | 28 | 24 |
| internal/modeltest | 1,110 | 983 | 211 |

Before the example migrations the survey built 209 of 997 analyzed
setups. The example population grew by 14 and its build count rose
from 9 to 24. At `5692bef7` the total was 225. The run at `11a74648` kept
every previous success and added ten setups in `internal/modeltest`.
These include a [clock at actor entry](../../internal/modeltest/entry_test.go),
[duration arithmetic](../../internal/modeltest/time_test.go) and a
[timer channel held across a step](../../internal/modeltest/timer_gc_test.go).
The [guarded package run](boundary.md#progress-coverage-and-scripts)
checks actual outcomes separately.

The survey walks the same SSA declarations and literals as block
generation in each package and its internal tests. It selects a single
Scenario pointer parameter, no results, no free variables and no open
type parameters. It uses unmodified source without per-test inputs or
overlays. Some setups belong to negative tests or loading tests with
empty actors. Each accepted setup must build in its own overlay with
the old runners guarded. This measures compilation only. It gives
no evidence of runtime agreement or the fraction of Go programs the
backend can handle.

Multiple actor groups and ordered invariants raised the build count
from 22 to 25. Acyclic branches enabled the new fixtures without
raising the survey count further. Channel support added JobResult,
QueuedResult, Stream and the select in TestDependencies. Actor
assertions raised the count from 29 to 33, including TestDelivery.
Direct mutex operations added TestEntry and TestEntryConflict.
Deferred unlocks and Actor.Index added four more setups across
TestInferredReductions, TestPartialAllocationOrder and TestWaitGraph.
The other three examples are Latency, PageHits and Restore.

Scalar actor panics added 13 setups, including TestInlineCheck.
Setup literals added three. Bounded loops added TestBranchResult,
TestLiveRegisters, TestNarrowIntegers, TestPhiMoves, memoryProbe and
snapshotGrid. Direct arithmetic helpers added TestRegisterInputs.

Shared structs, suspending methods and setup copies added TestCounter,
TestAliasMethod and TestAliasReceiver. The [method tests](methods.md)
compare the first two with both model modes. TestAliasReceiver uses a
method replacement in its original test. The survey builds its default
configuration only, so that build gives no evidence about replacements.

Bounded setup loops added TestConcurrentExplore and TestLoopFieldChanges.
The [setup tests](setup.md) compare the first across all 34,650 schedules
and replay both failing orders of the second. Of 120 analyzed setups
with multiple blocks, 101 contain direct lane declarations. The
[lane study](lanes.md) added six setups with scalar slots,
TestLaneMutexKey with private record fields and the first setup in
TestOperandOrderLanes with a comparison across a receive. That brings
the number of multi-block builds to ten. Of the eight lane setups,
six match both model graphs and two replay lock failures in both
directions.

The [call tests](../../compiled_call_test.go) added TestIntegralConstants
and TestClosureRelocation. Both agree with the default model and
Interpret on every prefix. All 75 previously built setups still build.
The general emitter and its corpus counts are unchanged by this work.

The [atomic study](atomics.md) at ce106817 retained all 77 builds and
added TestAtomic, TestNativeProjection, the atomic case of
TestOperandOrderActors and fusedSend. The compiled machine can run
the scenario in TestNativeProjection. Native replay still needs the model.

At 62049f15 the [wait group study](waitgroups.md) retained all 81 builds
and added the wait case from TestDependencies, lostUpdate, the direct
and deferred cases from TestReplacedOperation and TestWaitReason.
The survey uses the default model. It does not configure replacements
or check the text of deadlock diagnostics.

At 459d2046 the [condition study](mutexes.md#condition-variables)
retained all 86 builds and added six. TestSignalAndBroadcast,
TestWaiterSets and TestSignalInSetup agree on all 55 schedules.
TestConditionWaitGraph, TestWakeHistory and TestChannelAfterCondHistory
also build. The replay tests compare their failure causes and paths.
The original tests additionally inspect model-specific diagnostics.

At 059e6146 the [RWMutex study](mutexes.md#reader-and-writer-locks)
retained all 92 builds and added fusedWriter, queuedWriters,
TestUncontendedWriteLock and the writer in TestDependencies.
The [comparisons](../../compiled_rwmutex_test.go) cover all 247
schedules for those four setups and 618 more for the new fixtures.

At 64671d67 the [try-lock study](mutexes.md#try-locks) retained all
96 builds and added "load then Unlock" from TestLitmus. A failed
TryLock between the holder's load and unlock lets the second actor
set busy. The [replay test](../../internal/ssac/testdata/fixed/tryreplay.txt)
checks the failure and a schedule that releases the lock earlier.

At dedef6cf the survey retained those 97 builds and added four.
[Registration helpers](setup.md#registering-actors-through-helpers)
enabled the first two cases of TestWriterMutexWindows.
[Locks acquired in setup](mutexes.md#locks-acquired-in-setup) enabled
the third case and TestAnnouncedWriter. The compiled backend agrees
with both model modes on all 328 schedules for these four setups.

At cff6ff8b the survey retained all 101 builds and added five.
[Bound methods](setup.md#registering-actors-through-helpers) enabled
fusedUnlock, fusedDeferredUnlock, fusedWriteUnlock and fusedReadUnlock.
[Reader choices](mutexes.md#locks-acquired-in-setup) enabled
tryBehindWriter. Across these five setups the compiled backend agrees
with both model modes on all 18,045 schedules.

Of the 891 remaining setups at cff6ff8b, 80 first stopped at the straight-line
restriction on setup helpers. All 80 calls go to just two helpers.
[laneIndexUse](../../internal/modeltest/lanes_test.go) accounts for
41 and passes the worker index and slots to a callback after a pause.
[laneRead](../../internal/modeltest/lanes_refs_test.go) accounts for
39 and lets a separate actor read the slots through callbacks. Both
register workers in a loop.

At d10bd821 the compiler retained all 106 builds and added four calls
to laneIndexUse from TestLanesIndexUses. The [callback checks](lanes.md#callbacks-in-workers)
cover a direct subscript, integer conversions, a single-element slice
and an explicit bounds check. Each compiled graph agrees with both
model modes before and after symmetry reduction.

Of the other 37 calls to laneIndexUse, 31 first stopped at an unproven
use of the index or slice, three at an escaping element address and
three at the helper argument check. Some deliberately distinguish
workers. At that stage all 39 calls to laneRead first stopped at
the setup write to the package variable keptSlot.

At 28a817f7 the survey retained all 110 builds and added 12.
[Explicitly initialized globals](setup.md#package-variables-and-operand-order)
and [readers of worker slots](lanes.md#readers-outside-the-worker-group)
enabled ten cases of TestLaneKept. Seven reproduce the same panic
and choice sequence in both directions. Three complete sums match
both model graphs with and without symmetry. The other additions
are a saved slot address in TestLaneReferences and a read across
a receive in TestOperandOrderActors. The latter exposed a premature
load in the overlay. The fixed reader now matches the model on all
five schedules.

The next six builds come from two more uses of laneIndexUse and
four of laneRead. [Callback tests](../../compiled_lane_alias_test.go)
cover an index read through a pointer and a slot address copied in a
struct. [Range tests](../../compiled_lane_range_test.go) cover counting
matches, finding any match and tracking a maximum in a local or a
package variable. All six graphs match both model modes with and
without symmetry. This covers all seven cases where TestLaneKept
expects symmetry to reduce the search.

At 08bac07b the survey retained all 128 builds from 2e7ffc1c and added 29.
Ten use [initial values of package variables](setup.md#package-variables-and-operand-order).
Six more update a global in a method that ignores its receiver.
[Ordered scans](lanes.md#readers-outside-the-worker-group) added ten
cases of TestLaneKept. The overlay matches the panic and the passing
schedule for each. The last three come from
[formatting](mutexes.md#actor-assertions) in TestGoBehavior. Two of
these match native Go where both model modes report a limitation.
The input survey stayed at 13 of 168 at that revision.

Of the 39 calls to laneRead, 24 build. The other 15 include readers
that shrink a slice, build collections from slots or call an iterator.

Of the 840 setups rejected at 08bac07b, 61 first stopped at an unsupported
call and 61 at storage for a captured variable. These counts describe
the first diagnostic only. For example, a call to a helper that
recovers a panic can also require support for a deferred closure.

The next survey retained all 157 builds and added six. In
[TestUnusedCallback](calls.md#callback-and-element-arguments) a
constant guard keeps the callback unreachable. TestProtectedMemory
passes a pointer to a slice element to a helper under a lock. Its
six schedules match both model modes with ordinary scheduling.
[Deferred closes](channels.md#agreement-and-replay) added
TestDeferredClose and fusedDeferredClose. The other two builds
come from [peer reads](lanes.md#callbacks-in-workers) in
TestLanesIndexUses. Eight of the 41 calls to laneIndexUse now build.
Many of the remaining callbacks deliberately distinguish workers
and check the diagnostic when symmetry is unavailable.

Of the 834 setups rejected at 2f1d0198, 57 first stopped at storage for a
captured variable and 46 at an unsupported call. A change in the first
diagnostic can mean the compiler got further in the same setup. The
build totals count only setups that produced a test binary.

The next survey retained all 163 builds and added 15. Five come from
[initial buffers, closed channels and disabled select cases](channels.md#initial-buffers-and-disabled-cases).
[Setup callbacks](setup.md) added fusedClose and two variants of
TestLitmus. [Progress and script checks](boundary.md#progress-coverage-and-scripts)
added three builds each. A [named panic](control.md#panic-replay) in
TestNativeAliasPanic accounts for the last one. Twelve of the 120
multi-block setups now build. Of 819 rejections, 57 first stopped at
storage for a captured variable and 47 at an unsupported call.

The [inventory](../../compiled_inventory_test.go) retained those 178
sites and recorded two new builds after [named choices](boundary.md#progress-coverage-and-scripts)
landed. TestAmbiguousNames and TestScriptEntryLabel both build in the
default configuration. TestAmbiguousNames also runs in the guarded
package study. That survey had 817 emission rejections, including 57
closure cells and 46 unsupported calls. All three model modes now
run TestScriptEntryLabel in the [guarded package](boundary.md#progress-coverage-and-scripts).

[Helper recovery](calls.md#runtime-faults-and-recovery) brought the
total to 183 builds. TestRecover, TestRecoverAfterPark and
TestUnrecoveredRuntimeError all built individually and ran in the
guarded package. The survey retained every previous build, including
all 18 case setups. Of the 997 ordinary setups that passed analysis,
814 still failed emission.

At `62e0adbe`, 194 ordinary and 18 case setups built. The 11 new
ordinary sites cover three Go behavior cases, TestRecoverValue,
TestRecoverNested, TestRecoverRepanic, two TestLegacyPanicNil setups
and three [predicate checks](boundary.md#progress-coverage-and-scripts).
All 1,124 ordinary sites and 173 case sites were present. The survey
built the first 190 ordinary and 18 case setups in shards, then
repeated emission for all sites and built the new predicate and
checked recovery cases individually. No previously successful site
left the build set. Of the 997 ordinary setups that passed analysis,
803 still failed emission. See [the reproduction steps](implementation.md#verification-during-implementation)
to compare individual sites and test outcomes.

At `98da3338` six build shards covered all 200 ordinary builds.
Matching packages and declarations retained all 194 earlier builds.
TestLaneOther added two peer writes. TestFastLoopLimit, TestLoopLocal,
TestDependencies and TestSynchronization added one each. Of the 997
ordinary setups that passed analysis, 797 still failed emission.

At `bd23f106` seven shards built 203 ordinary setups. The three
additions are TestDependencies, TestMap and TestRangeKeys.
[Generic helper iteration](maps.md) at `7426c186` added a separate
guarded build of TestRangeBlankKey. Repeating emission across all
1,124 sites retained the earlier builds. Of 997 analyzed setups, 793
still failed emission.

[Word operations](../../internal/ssac/bits.go) added TestYield and
the platform integer case in TestGoBehavior. Both built separately
with the old runners guarded. Emission retained all 204 other builds
and all 21 case setups. Of 997 analyzed ordinary setups, 791 still
failed emission. The [word tests](../../internal/ssac/testdata/variants/bits_test.go)
exercise carry, borrow and multiplication across steps on amd64 and
386. Division and remainder still need panic edges.

[Sentinel identity](../../internal/ssac/sentinel.go) added three
default builds from TestImportedSentinel. These use unedited source.
The [package study](../../compiled_package_test.go) also runs the
original test with its own overlay. It rejects three changed globals
and accepts one unaffected error. Repeating emission
retained all earlier builds and left 788 ordinary sites rejected.

```sh
SCHEDTEST_STUDY_COVERAGE=1 go test -timeout 15m -count=1 -v \
  -run '^TestCompiledFixedCoverage$' .
```

### How many setups with inputs can compile?

The run at `2c5ea87f` built **23 of 169** analyzed setups, the same
sites as at `5c1bfb11`. [TestParkedReader](../../internal/modeltest/sync_test.go)
uses the input to select both an actor name and a lock operation.

The [case input survey](../../compiled_coverage_test.go)
found 174 closed, nonvariadic two-parameter setups at `11a74648`
on linux/amd64. Of the 169 that passed default analysis, **22 built with
fixed storage**. The earlier survey found 173 setups with 21 builds
in `internal/modeltest`. The [indexed example](../../examples/indexed/indexed_sched_test.go)
added one setup and one build. The seven from
9f81656a still build, including addTwo, a pointer case with an array
and an invariant. The inline setup in TestCases added an input-dependent
worker count at e5218a6f. Scalar atomics added publish, which uses
a boolean input to select correct or early publication. Signal channels
and wait groups added [reuse and increment](atomics.md#mutation-checks).
The run at 459d2046 retained all eleven builds from 62049f15 and added
notification and readCursor. All five mutation setups now run together
through [one test boundary](boundary.md#building-and-binding).

None of the 37 analyzed multi-block setups built. Those include 36
in internal/modeltest and the dining philosophers example, which uses
an array of mutexes and an optional channel with input-dependent capacity.

The survey retained all 13 builds at 059e6146, at 64671d67 after
adding [bounded row indices](boundary.md#passing-case-inputs),
at dedef6cf with setup helpers and locks, at cff6ff8b with bound
methods and reader choices and at d10bd821 with helper loops and
callbacks. [Variable channel sizes](channels.md#channel-capacity-from-a-case-input)
retained all thirteen and added TestChannelWaitHistory. The compiled
case replays its failure at two capacities.

The next run retained all 14 builds. TestEventually checks four
targets including the initial state, an intermediate state and a
failure replay. [Panic helpers](control.md#panic-replay) added
TestNativeCasePanic, TestNativeGenericIdentifier and TestNativeNamedPanic.

At `98da3338` all 18 still built. TestCaseSyncFields and
TestCaseSyncFieldsInUse raised the count to 20. Both factories
compile. The second test expects binding to reject the supplied
input before any actor can run.

The next survey retained all 20 builds and added TestCaseGenericIdentifier
with a [generic case input](boundary.md#passing-case-inputs). The
remaining 147 analyzed sites failed emission.

The [random programs](../../internal/modeltest/random_test.go) now pass
the input check for their `[2][3]int` operations. The first rejection
in randomLocks is a condition backed by an RWMutex. In randomTimers
it is an array of receive-only timer channels.

The survey logs the setup block count with each rejection. Of those
37 setups, three stopped inside an input-dependent branch. The branches
in scripted and TestNativeCleanupOrder change actor registration order.
TestNativeImplicitSwitch also allocates state on one arm. Seven other
setups stopped at storage for context.Context or context.CancelFunc.
Each rejection gives only the first obstacle. For example, scripted
also uses named choices, a goroutine and a timer.

This survey selects functions by signature. It includes negative tests
and setups whose second parameter is a linear history. A build does
not exercise the original test's configuration or inputs. Keep these
counts separate from the single-parameter survey above.

The [agreement test](../../internal/ssac/testdata/caseinput/check.txt)
uses a [separate fixture](../../internal/ssac/testdata/caseinput/input.go).
Varying two counts from 1 to 4 and the invariant limit from 0 to 3
gives 64 inputs each for Pick and Conditional. A second fixture adds
18 inputs for Grid. Each setup uses one compiled factory.

* Pick lets one actor change the count before another calls Choose,
  while it is parked or after it returns. For a passing input the
  exhaustive search must find twice the original count plus the new
  count in complete schedules.
* Conditional uses a branch to set an initial value through an alias
  and select one to three workers. Each worker pauses once and then
  increments that value. Passing inputs have 1, 6 or 90 schedules.
* [Grid](../../internal/ssac/testdata/caseinput/array.go) stores a
  nested array in a struct. An actor chooses a column and pauses
  before adding its first row to its second. Another actor changes
  one source element. Each passing input has 12 schedules.

The walk compares offers at every prefix and invariant results after
each step against the default model, Interpret and ModelCompare. The first
two modes also agree with the compiled machine on state merges in
both directions. ModelCompare gives each prefix a fresh state ID.
With the old runners guarded, the test checks ordinary, compact
with Audit, exhaustive and all three reduction modes with Verify.

```sh
SCHEDTEST_STUDY_COVERAGE=cases go test -timeout 15m -count=1 -v \
  -run '^TestCompiledFixedCoverage$' .
go test -count=1 -run '^TestFixedCase$' .
go test -count=1 -run '^Test(RunMutations|Fixed(Condition|RecordResults|Mutation))' .
```

### Do transitions allocate?

The [allocation study](../../compiled_transition_test.go) first finds
all reachable states. It then calls Offer for every actor in each
state, Delay for the next clock move, Resume for each choice
including a clock advance, and Check where available. It calls
Eventually and both halves of each response on every source state
that has those checks. Each pass visits all transitions, including
those that lead to an already known state. The
[test](../../internal/ssac/testdata/fixed/transitions.txt) checks
the step count and measures 25 passes with testing.AllocsPerRun.
The build disables both older runners.

At `bc261290` with Go 1.27.5 on linux/amd64 and linux/386, all 24
machines measured zero heap allocations per pass. The table gives
the size of one copied snapshot and the number of transitions in
a pass. Drain reserves room for 64 messages even though the input
selects capacity one.

| Setup | Bytes on amd64 | Bytes on 386 | Transitions |
| --- | ---: | ---: | ---: |
| PageHits | 80 | 40 | 2,804 |
| Latency | 88 | 44 | 2,994 |
| transferFixed | 264 | 136 | 4,332 |
| WrappedCallback | 56 | 28 | 9 |
| RebindElement | 136 | 68 | 8 |
| PeerOffset | 72 | 36 | 112 |
| DeferredHelper | 96 | 72 | 18 |
| AtomicClose | 96 | 68 | 26 |
| Drain with a case input | 648 | 600 | 18 |
| Initial | 88 | 68 | 5 |
| Disabled | 56 | 36 | 5 |
| CapturedLoop | 48 | 24 | 21 |
| PollTwice | 56 | 44 | 7 |
| Responses | 16 | 8 | 2 |
| Alias | 176 | 88 | 7 |
| Nested | 472 | 236 | 12 |
| LocalRange | 224 | 112 | 12 |
| Borrow | 104 | 52 | 5 |
| Totals | 304 | 152 | 7 |
| exercise | 112 | 56 | 7 |
| Variable | 56 | 44 | 104 |
| Pending | 128 | 92 | 110 |
| Controlled | 112 | 76 | 70 |
| Ticking | 136 | 96 | 210 |

This measurement excludes setup, graph discovery, the public state
ID table, search and failure reporting. It leaves the cost of copying
larger snapshots and timing parity with saved plans open.

```sh
SCHEDTEST_STUDY_ALLOCS=1 go test -count=1 -v -run '^TestCompiledTransitionAllocs$' .
```

### Runtime and integration

The [dynamic fixture](../../internal/ssac/testdata/dynamic/program_test.go)
compares traces, counts, failure and replay, and 110 instruction
limits in separate processes. It exercises recursive suspension,
defers, recovery, branch-dependent interfaces, generics, overlapping
slices, a map of pointers and a timer racing channel delivery. It
runs with and without shared-memory scheduling. The workflow run
adds cases, histories, linearizability checks, scripts, replacements,
cancellation, contracts and replay. The general emitter shares the
runtime with its control, so agreement alone cannot detect a semantic
bug in a shared primitive.

The [binding fixture](../../internal/ssac/testdata/binding/) uses
an external test package, a build tag, named and inline setup, runtime
case input and an installed trace callback. It repeats searches on
one machine. Binding resolves current literals and changed imports
at a stable source position. A displaced setup or missing compiled
body fails before search. Ordinary go test can launch a separately
built child with the test selection and cancellation context. A
returned Machine, process-local callback, globals and checkpoint
identity belong to that executable. A child cannot install generated
functions in an already running parent. The variant study runs the
reference tests to discover source settings and would duplicate
external effects in a user workflow.

**Build experiment.** The [explicit test boundary](boundary.md)
uses ordinary go test. It discovers local setups from source, builds
one package overlay on demand and delegates only the selected tests.
Later runs can reuse the binary after checking both build graphs.
[Case inputs](boundary.md#passing-case-inputs) can change the initial
state, channel capacity, the number of choices and the active size
of the final group within a fixed layout.
The callback runs once in the compiled process. Package initialization,
TestMain and code outside the callback run again. The CLI still
generates hybrid regions.

**Retirement decision.** Preserve schedgen, its outputs, the interpreter,
ModelReference, ModelCompare, Interpret and the CLI flags. No replay or
checkpoint format changed. Migration still needs equivalent saved-plan
scheduling for channels and the row buffer, live dynamic snapshots at
near-plan cost, input-dependent loops and actor registration,
coverage and profiling across processes, complete observer and
method-wrapper support, and independent agreement tests.
No existing package has been switched over or deleted. No build without
both old implementations has passed the repository suite.

## Reproduction

The [samples](samples.csv) contain 1,580 benchmark
measurements, with 20 samples per series, workload and mode. Go 1.27.5,
linux/amd64, AMD Ryzen 9 9950X3D2, GOMAXPROCS 8 and GOMEMLIMIT 4GiB.
Each sample starts a new test process, warms up the machine and uses
a 100 ms benchmark target with allocation reporting. Reverse the order
of executables each round. The unit is a complete repeated search,
excluding compilation and setup. The benchmark requires identical
Stats within each binary. See the [harness](../../compiled_bench_test.go)
for exact inputs. The scan, generated overlay and tests use only local
sources.

* The baseline series used f85561fc. The rollback comparison used
  b3b3486a with the fixed-only selection in e8df6788. The matrix used
  the code in 8ceaeaad. The PageHits and Latency plan sources match
  6f5c85e9.
* The loops series compares the earlier region binaries from 966b84f4
  with c344796b. The latter includes 93394023. The two measured loops
  vary one operation at a time. The later fixture also includes an
  untimed calibration function.
* The experiments series uses separate source copies at 05fd0f06
  plus the boundary fixture and one patch per candidate. The baseline
  series used different binaries from one checkout. Machine load was
  not controlled throughout. Some test builds and suite runs overlapped
  sampling. Loop samples were restricted to CPUs 0 through 7. Treat
  small differences, cache-sensitive build costs and one-off cold
  runs as exploratory. Repeat under idle conditions before release.

Run the differential tests and build fresh benchmark binaries from
the repository root. Set GO_TEST_TREE to the test directory extracted
from the matching trusted Go source release. Set GO_SRC to the installed
Go source tree if it is outside GOROOT.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
go test -count=1 -run '^Test(Fixed(Indexed)?|Compiled(General|Binding|Counters|Dynamic))$' .
SCHEDTEST_GO_TEST="$GO_TEST_TREE" SCHEDTEST_GO_SRC="${GO_SRC:-$(go env GOROOT)/src}" \
  SCHEDTEST_STUDY_INVENTORY="$(mktemp -d)" \
  SCHEDTEST_STUDY_BASELINE="$PWD/docs/compiled-overlay/go1.27.5-linux-amd64" \
  SCHEDTEST_STUDY_CORPUS=1 SCHEDTEST_STUDY_WORKFLOWS=1 \
  go test -timeout 35m -v -count=1 -run '^TestCompiled(Corpus|Workflows)$' .
export SCHEDTEST_STUDY_BENCH="$(mktemp -d)"
study() {
  go test -count=1 -timeout 20m -v -run '^TestCompiledBenchmarks$' .
}
study
SCHEDTEST_STUDY_FIXED=1 study
SCHEDTEST_STUDY_LOOPS=1 study
SCHEDTEST_STUDY_DIAG=1 study
SCHEDTEST_STUDY_LOOPS=1 SCHEDTEST_STUDY_DIAG=1 study
```

Each run logs its own directory. SCHEDTEST_STUDY_BUILD=1 stops
after smoke tests. Compare plan.txt and fixed.txt with benchstat.
For an optional experiment make an independent checkout and apply
one patch with `git apply --unidiff-zero docs/compiled-overlay/leaf.patch`
or the corresponding live.patch command. Run TestCompiledCounters and
the loop measurements there. For CPU and allocation profiles, run
the retained PageHits binary from examples/race with
`-test.run=^$ -test.bench=^BenchmarkStudyPageHits$ -test.benchtime=2s`
and separate -test.cpuprofile and -test.memprofile files. Inspect
them with go tool pprof and the alloc_space sample index.

The branch passed go test ./..., go vet ./..., the race detector
on the root and all 777 model tests and fuzz targets in eight shards,
the crosscheck suite on the root, model tests and examples, the
runner-agreement seeds and focused region checks on amd64 and 386.
The first 386 run found an architecture-dependent field-load fixture.
Using int64 keeps its straight-line block intact on both widths.

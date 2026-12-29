# Compiled model searches after retirement

[Run and RunBenchmark](boundary.md) build a child that runs compiled SSA
under ordinary `go test`. A setup can use a
fixed snapshot or managed frames. Both use the model's schedule.
The interpreter and `schedgen` have been removed. See the [migration
guide](../schedgen.md) for entry points and replay compatibility.

## Behavioral checks

The comparison revision is `b884ccc1`. Use the [pinned checks](implementation.md#pinned-comparison)
to run old code outside the current checkout. The current tests retain
native Go comparisons, handwritten value machines, recorded dynamic
observations and a digest of frame schedules. `ModelCompare` checks
the storage implementation using the same compiled operations as the
optimized search. It cannot independently catch a shared compiler error.

The model package and examples were tested with `crosscheck`, including
the 107 declared variant selections and 25 named configuration cases.
The direct package audit also passed its 185 selections. Both frozen
reference runs passed, including the original CLI and generator tests.
Two examples expose transient states under shared-memory scheduling.
The payment audit runs in a defer. The queued send occurs before the
unread count is recorded. The crosscheck recognizes only the matching
operation and invariant in each example.

| Upstream selection | Native passed | Compiled passed | Compiled skipped |
| --- | ---: | ---: | ---: |
| Go programs | 320 | 320 | 0 |
| Standard library | 346 | 302 | 44 |
| x/sync | 9 | 9 | 0 |

The [corpus results](results.md#coverage-and-integration) describe the
selection and exclusions. Skipped tests give no evidence of support.

The frame survey compiled 3,347 distinct blocks. Of the source
population it accepted 1,012 of 1,140 ordinary setups and 169 of 174
two-parameter setups. The denominator includes intentional rejection
tests. A binary containing the union of the accepted operations passed
28 model tests with only managed frames. The allocation studies found
zero allocations per pass in all 104 transition loops, including the
24 original probes. This excludes construction and search storage.

The root runs used disjoint, anchored filters. All 812 ordinary and
822 race plus crosscheck selections ran once in their respective
batches. Eleven opt-in studies skipped in each. The ordinary run
found a receiver fixture using `Verify` with unmerged searches. The
race plus crosscheck run also found this in the witness, wait group
and operand order tests. Focused reruns passed after separating
unmerged searches from verification. Tests still verify reductions
on merging machines.

The ordinary model run passed 780 of 781 top-level selections in
the frozen checkout. The copied-program fuzzer compiled its own
temporary modules without a boundary. All eight seeds passed with
their own `Run` boundaries on rerun. The other packages passed
418 tests, with one Go 1.28 flag check skipped on Go 1.27.5.
Focused linux/386 checks passed in five packages. `go vet ./...`
passed. These totals combine full batches and focused reruns.

The race run of the model package recorded 748 passes, 31 skips,
two failures and no race reports. During that build an edit to the
copied-program harness moved two later setups after their registrations had been generated.
Both reported missing compiled scenarios. A frozen copy of the
differential test file, its queue declarations and a package boundary
passed all four top-level selections under `-race -tags=crosscheck`,
including the eight copied-program seeds.

## Build cost

Five runs per package used Go 1.27.5 on linux/amd64, `GOMAXPROCS=4`,
a shared Go build cache, a fresh schedtest cache per trial and
`go test -count=1 -v -run` with an anchored test name. This measures
the full command at `aa41058d`, including the host test binary.
The first miss includes compiling a new overlay. Subsequent misses
can reuse Go build artifacts. Each hit required a reuse message and
a passing test. See the [samples](retirement-builds.csv).

| Package | First miss | Median miss | Median hit | Different test, same configuration | Child bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| rowbuffer | 6.23 s | 1.08 s | 400 ms | 510 ms | 26,079,194 |
| variants | 8.54 s | 1.31 s | 498 ms | 403 ms | 35,274,231 |
| binding | 8.00 s | 2.11 s | 585 ms | | 31,071,535 |

The whole `internal/modeltest` package is a stress case. It built
1,852 generated Go files and a 306,944,723-byte child at `cd7888d7`.
A single benchmark invocation took 7 min 5 s with the Go cache warm
and other tests running. In a separate race run, instrumenting the host
and child took 23 minutes before the first test began. That child was
498,895,272 bytes. The package deliberately declares invalid
source edits, including absent files. The cache declines to store
a child when it cannot identify all dependency inputs. Filtering a
test in this package still pays the whole build cost.

## Repeated searches

The [raw observations](retirement-search.csv) record two batches.
The first used 100 ms samples while other tests were running. It
left the confidence bounds for Transfer and CompileSentinel above
the target. The second started after the tests finished. Before
starting that batch we set 150 ms for fixed workloads and 400 ms
for managed workloads. The table uses only the second batch.

Each batch ran 20 pairs per workload. The two sides alternated
which binary ran first. Processes ran on logical CPU 5 of a Ryzen 9
9950X3D2 with `GOMAXPROCS=1`. The baseline uses `b884ccc1`. The fixed
binaries use `027fb949` and the managed binary uses `cd7888d7`.
Search timing excludes package builds and test process startup.
Transfer explored 25 states and 37 steps over 14 runs, retaining
9,592 bytes on both sides. SparseHeapWarm took six steps.

Times are rounded medians in ns/op. Each ratio is the median of
the 20 per-pair time ratios, compiled divided by baseline. The upper
bound is the 97.5th percentile of 10,000 bootstrap medians resampling
whole pairs. Bytes and allocations per operation are baseline / compiled.
Unqualified rows compare the fastest measured layout on each side.
PageHits and Latency also show like-for-like layouts.

| Workload | Layouts | Baseline | Compiled | Ratio | Upper | Bytes | Allocations |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| CompileSentinel | interpreter / managed | 34,416 | 30,820 | 0.899 | 0.913 | 46,064 / 39,824 | 159 / 147 |
| JobResult | interpreter / copy | 26,626 | 5,562 | 0.209 | 0.210 | 19,956 / 3,828 | 155 / 16 |
| Latency | compact / copy | 449,628 | 185,106 | 0.412 | 0.414 | 299,904 / 3,992 | 104 / 17 |
| Latency/copy | copy / copy | 15,057,387 | 185,106 | 0.012 | 0.013 | 41,732,504 / 3,992 | 1053 / 17 |
| Latency/compact | compact / compact | 449,628 | 199,952 | 0.447 | 0.449 | 299,904 / 8,800 | 104 / 85 |
| PageHits | copy / copy | 219,290 | 130,488 | 0.596 | 0.601 | 396,701 / 3,963 | 39 / 17 |
| PageHits/copy | copy / copy | 219,290 | 130,488 | 0.596 | 0.601 | 396,701 / 3,963 | 39 / 17 |
| PageHits/compact | compact / compact | 222,002 | 183,955 | 0.828 | 0.832 | 145,760 / 11,712 | 118 / 102 |
| QueuedResult | interpreter / copy | 35,675 | 4,254 | 0.119 | 0.120 | 39,380 / 3,316 | 291 / 16 |
| SparseHeap | interpreter / managed | 70,446 | 60,953 | 0.865 | 0.873 | 82,681 / 70,401 | 280 / 257 |
| SparseHeapWarm | interpreter / managed | 8,964 | 8,802 | 0.971 | 0.987 | 3,572 / 3,572 | 19 / 19 |
| Stream | interpreter / copy | 28,480 | 4,140 | 0.145 | 0.147 | 23,284 / 3,892 | 170 / 17 |
| Transfer | interpreter / managed | 20,113 | 19,955 | 0.992 | 0.995 | 3,572 / 3,572 | 19 / 19 |
| transferFixed | interpreter / copy | 2,100,451 | 456,044 | 0.217 | 0.218 | 5,684 / 6,771 | 21 / 18 |

All ten matched workloads met both timing targets on this machine.
`benchstat` found lower times on every row (20 samples per side,
p < 0.001). The narrowest margin was Transfer at about 0.8%.
The row buffer used 1,087 more bytes per search while making three
fewer allocations. The byte counts include amortized workspace
growth and depend on the duration of a batch.

PageHits and Latency compare against saved plans at 2,804 and 2,994
steps. JobResult, QueuedResult, Stream and transferFixed compare against
the interpreter at 32, 33, 34 and 4,332 steps. Their [old generated
plans](baseline.md#unmatched-searches) have different choice boundaries.
The ratios for those four workloads establish parity with the model
graph only. Old checkpoints and scheduling choices require migration.

These commands describe the harness at the measured revisions. For
current timings, see [the benchmark guide](../performance.md#speed-and-memory).
To reproduce the comparisons, check out `b884ccc1` and the two
candidate revisions in separate Git worktrees. Keep the Git history
available for the saved plan fixtures. Build the [study binaries](baseline.md#repeating-measurements)
with `SCHEDTEST_STUDY_BUILD=1` and each of `SCHEDTEST_STUDY_FIXED`,
`SCHEDTEST_STUDY_CHANNELS` and `SCHEDTEST_STUDY_ROWS` set to 1 in
separate invocations. Run `-test.run=^$ -test.bench=^BenchmarkStudy
-test.benchmem -test.benchtime=150ms` in the corresponding example
package. Use the row study for transferFixed. Select `.plan.test` for
the two plan controls and `.model.test` for the other four controls.
Use `.fixed.test` for the candidate. Verify step counts in each pair.

For the managed measurements use `go test -c ./internal/modeltest`.
Run the binaries from `internal/modeltest`. The baseline uses the
ordinary test binary. Run the candidate host with a dedicated
`TMPDIR`, preserve the `compiled.test` child
while it runs, and execute the child directly from `internal/modeltest`.
Use `-test.bench='^Benchmark(Transfer|SparseHeap|SparseHeapWarm|CompileSentinel)$'`
and `-test.benchtime=400ms`. Run each sample in a new process.

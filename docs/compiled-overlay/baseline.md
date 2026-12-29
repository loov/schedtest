# Search baselines for the compiled backend

Run the [graph comparisons](../../internal/ssac/testdata/baseline/graph.go)
before timing a change. The [current tests](../../compiled_schedule_baselines_test.go)
read the frozen plans from Git revision `b884ccc1`. They omit obsolete
registration calls and adapt the old scheduler parameter to
`*schedtest.Scheduler` in a temporary copy. Check for skipped comparisons
when the checkout lacks that revision.

The original study used inputs from `bc282780` and compared the
example packages at `084504a6` with Go 1.27.5 on linux/amd64. The key
sizes include padding and exclude pointed-to data. The model stores a
four-byte ID in the key and keeps its snapshots separately.

```sh
go test -count=1 -v -run '^TestCompiled(Matched|Channel|RowBuffer)Schedules$' .
go test -count=1 -run '^Test(FixedChannel|CompiledChannelOutcomes)$' .
```

## Matched searches

[PageHits](../../examples/race/race_sched_test.go) has four handlers and
checks that the hit count never exceeds the number of completed requests.
[Latency](../../examples/indexed/indexed_sched_test.go) has three requests
with three choices each. The invariant requires an update in at least one
of buckets 0, 2048 and 4096 before the first response.

| Scenario | States excluding entry | Steps | Runs | Plan key bytes | Compiled key bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| PageHits | 1,120 | 2,804 | 1,688 | 80 | 80 |
| Latency | 1,014 | 2,994 | 1,990 | 32,840 | 32,840 |

[The test](../../compiled_schedule_baselines_test.go) calls each saved plan
constructor directly. It checks actor labels, enabled variants, all shared
values including every histogram bucket, invariant results and state
merges in both directions. Each machine must complete the same work with
default options and with audited compact rollback. Neither run uses a
reduction. A separate [failure check](../../internal/ssac/testdata/baseline/PageHits.txt)
requires hits to equal completed requests. The two machines must
minimize the lost update to `2,2,3,3,3,2` and replay one another's
witnesses. Keep the stronger check outside the timed runs.

## Unmatched searches

The [channel](../../internal/ssac/testdata/fixed/channels.txt) and
[row buffer](../../internal/ssac/testdata/fixed/rowbuffer.txt) tests
originally compared the saved plan with both default and interpreted
models. Today the comparison uses compiled scenarios.
The walk checks every shorter prefix first, then breaks ties by
actor and variant. Each prefix below selects variant zero. The last
two columns count enabled choices for the actor after the prefix.

| Scenario | Saved key bytes | Prefix | Actor | Plan | Model |
| --- | ---: | ---: | ---: | ---: | ---: |
| JobResult | 80 | 1 | 1 | 1 | 0 |
| QueuedResult | 240 | 0 | 0 | 1 | 0 |
| Stream | 192 | 1 | 1 | 1 | 0 |
| Transfer | 232 | 2 | 2 | 0 | 1 |

The saved channel plans expose a separate close or queue registration.
The [handoff choices](groups.md#channel-scheduling-differences) can
also differ. The typed channel tests currently match the model.

In Transfer the first reader blocks on its first step in the plan.
In the model it can still attempt the lock. The writer schedules
`0,1` and `1,0` also lead to distinct column assignments in the plan
but merge before either lock in the model. The [adjusted plan](results.md#row-buffer-scheduling)
accounts for all 4,332 steps. It remains a test adapter. Do not compare
the speed of the 2,350-step saved plan with that search.

The [Transfer replay check](../../internal/ssac/testdata/fixed/rowbuffer.txt)
counts suffixes of each state and intersects the two schedule graphs.
Of 134,653,632 complete plan schedules, 31,125,216 run successfully
as incomplete model prefixes. None complete on both machines. The
model has 20,413,229,920 complete schedules. Replaying
`0,0,0,1,1,1,2,0,1,2,2,3` on the model leaves both writers unfinished.
Adding the four actor entries and releasing the last lock immediately
gives `0,1,2,3,0,0,0,1,1,1,2,0,1,2,2,2,3`, which delivers the expected
rows. A separate delivery predicate checks the model against the
adjusted plan throughout all 1,388 states. This mapping only covers
Transfer.

### Can saved channel schedules be shortened?

The [terminal walk](../../internal/ssac/testdata/baseline/outcomes.go)
enumerates every complete sequence of actor numbers and variants with
a compiled machine and a frozen plan. The two machines reach the same sets
of terminal values. No complete sequence is common to both. The walk
also tries every compiled sequence that is a subsequence of a saved
one. Unmapped counts saved schedules where no deletion preserves the
result. Ambiguous counts those where one deletion preserves the result
and another changes it.

| Scenario | Saved | Compiled | Unmapped | Ambiguous |
| --- | ---: | ---: | ---: | ---: |
| [JobResult](../../internal/ssac/testdata/baseline/JobResult.txt) | 90 | 39 | 0 | 0 |
| [QueuedResult](../../internal/ssac/testdata/baseline/QueuedResult.txt) | 156 | 39 | 38 | 10 |
| [Stream](../../internal/ssac/testdata/baseline/Stream.txt) | 270 | 122 | 104 | 0 |

For QueuedResult, replaying the saved schedule `0,2,0,2,1,1,0`
records cancellation and leaves one buffered value. Removing two
steps to get `0,2,0,1,1` preserves that result. Removing a different
pair gives `0,2,1,1,0`, which delivers 7 instead. All 33 saved direct
handoffs have no result-preserving projection. The compiled handoff
uses a new variant, as in `0,1,1.1,0,2`. The test replays these
witnesses through `Options.Schedule` and checks completion and values.
Matching only the final outcome set cannot establish replay compatibility.

## Matched timings with source variants

The [160 observations](matched-samples.csv) use the compiler at
`40c03124` with the benchmark harness extended to include PageHits
compact rollback. Both graph checks passed before timing. Each binary
ran in a fresh process for each of 20 rounds with the order reversed
on alternate rounds and a 100 ms benchmark target. The machine was
Oak, a Ryzen 9 9950X3D2 running Go 1.27.5 on linux/amd64. No other
study ran during measurement.

| Workload | Storage | Plan µs | SSA µs | Paired median SSA / plan | Upper 95% | Allocations per search on each |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| PageHits | Copy | 200.0 | 194.6 | 0.9719 | 0.9831 | 39 |
| PageHits | Compact | 218.0 | 213.5 | 0.9776 | 0.9995 | 118 |
| Latency | Copy | 14,701.8 | 14,581.3 | 1.0006 | 1.0196 | 1,053 |
| Latency | Compact | 445.8 | 447.2 | 0.9935 | 1.0150 | 104 |

The fastest setting for each workload met both timing targets in
this series. Full-copy Latency narrowly missed the point target.
The ratio is the median of the 20 within-round ratios. Dividing the
two time columns gives a different statistic. Use the same
[resampling procedure](results.md#execution-and-storage) for each row.
Channel and row-buffer schedules remain unmatched. Repeat these
measurements after changing frame layout or state storage.

## Repeating measurements

On an idle machine, use the [benchmark harness](../../compiled_bench_test.go)
for the matched searches. Record the revision, Go version, architecture
and CPU alongside the samples. On Oak the original timings used eight
cores and a 4 GiB Go memory limit.

```sh
git rev-parse HEAD
go version
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
export SCHEDTEST_STUDY_BENCH="$(mktemp -d)"
taskset -c 0-7 go test -count=1 -v -timeout 20m -run '^TestCompiledBenchmarks$' .
```

Compare matching workloads in `plan.txt` and `fixed.txt` in the logged directory. The harness
times both full copies and compact rollback for each workload. Use the [paired median procedure](results.md#execution-and-storage)
on each series. Rerun the [package build](boundary.md#building-and-binding)
and [whole command measurements](boundary.md#whole-command-timing)
separately. Preserve the child build log, executable size and hit or miss
for each invocation. Search timing excludes those costs.

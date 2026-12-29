# Shared structs and suspending methods

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [the counter walkthrough](../first-test.md) for a current test.

The [basic counter](../../examples/basic/counter_test.go) now runs
with both old runners disabled. The two actors call the same method,
which can park on a lock. Its deferred unlock runs before the caller
increments the completion count. The compiled search matches both
model modes on all six schedules.

## How a call suspends

[Setup](../../internal/ssac/record.go) assigns one world slot to each
scalar, fixed array or mutex in a struct. A field path selects the same
slot through repeated address operations, aliases and nested structs.
That slot determines the journal entry and the read or write mask.
Setup can also copy a struct with only scalar fields. A swap takes both
snapshots before the first store, including fields with zero values.

The [compiler](../../internal/ssac/helper.go) expands direct calls
before computing live registers. It binds a pointer receiver or
argument to known setup storage and gives each expansion its own
registers. A helper can take the current actor, use its index, step,
choose, lock, unlock, call another helper and return a scalar. The
caller saves live arguments and intermediate values at each pause.
A returned value becomes an assignment to the original call result.
Methods can also return pointers to flattened scalar fields. In
[Escape](../../internal/ssac/testdata/structcase/program.go), the actor
keeps one result across a pause and writes through a second result.
Both addresses must identify the same nested field and leave the
adjacent field unchanged.

The [lock analysis](../../internal/ssac/mutex.go) tracks how many
deferred unlocks belong to each helper. On return it pops just those
locks. In Nested, a second actor must remain blocked on the outer lock
while the first actor pauses between calls. Each call acquires the same
inner lock, so leaving it locked would also change the graph.

The initial experiment accepted one ordinary block per helper, with
an optional empty recovery block. The [call study](calls.md) extends
this to branches, loops, multiple scalar results, local closures and
bounded recursion. Expansion is capped at 32 levels and 65,536 helper
instructions per actor or check. The loop bound includes removed calls,
returns and field selections. A setup type with a declared invariant
or lock order is rejected. Temporary struct allocations used to
initialize a literal can still occupy world slots.

## Checking the graphs

The [struct tests](../../compiled_struct_test.go) and [mutex tests](../../compiled_mutex_test.go)
build each scenario with the old runners guarded. A second build walks
all prefixes against the default model and Interpret separately. The
walk checks choices, labels, state merges, invariants and termination.
The separate SharedMemory tests run the model with extra scheduling
points, including between individual writes. They check all four
reductions under Verify. The fixed emitter uses ordinary scheduling.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Basic counter | 8 | 12 | 5 | 6 |
| Fields | 14 | 20 | 7 | 8 |
| Loop and Repeat, each | 3 | 3 | 1 | 1 |
| Pause | 2 | 2 | 1 | 1 |
| Nested | 38 | 52 | 15 | 16 |
| Results | 11 | 11 | 2 | 2 |
| Initialized and TestAliasMethod, each | 1 | 1 | 1 | 1 |
| MethodCounter | 53 | 99 | 47 | 168 |

[MethodCounter](../../internal/ssac/testdata/mutex/method.go) moves
both pauses of the three-actor Counter into a method. The
[plan comparison](../../internal/ssac/testdata/fixed/mutexplan.txt)
also checks the lock and count in every state against the same
generated CountPlan. It matches choices by actor and variant because
the plan uses different labels.

## Where compilation stops

At 6863becc the [survey](results.md#how-many-setups-can-use-typed-snapshots)
built 65 setups. Each of the remaining 932 reports only its first blocker.
The compiler stopped on 169 unsupported shared types, 120 setups
outside the single-block form, 111 unknown setup calls, 106 external
structs or types with contracts and 89 unsupported calls in actors
or checks. Twelve setups reached helpers outside the straight-line subset.
These counts include negative tests. Removing a first blocker can
expose another one.

The [setup study](setup.md) follows up on bounded branches and loops.
It also counts direct lane declarations beyond the first rejection.

## Cost per complete MethodCounter search

| Storage | Plan µs | Fixed µs | Paired ratio | Upper 95% | Plan → fixed bytes | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Copy | 8.289 | 8.071 | 0.9809 | 0.9933 | 13,452 → 13,452 | 26 → 26 |
| Compact | 10.357 | 9.553 | 0.9229 | 0.9348 | 15,688 → 15,664 | 78 → 77 |

Both upper bounds fall below the proposed 1.05 threshold for this
workload. Copying was faster on both sides. The [samples](method-samples.csv)
come from 20 rounds on linux/amd64, Go 1.27.5, AMD Ryzen 9 9950X3D2,
with the sources in 57367108. Each round reversed the previous binary
order. Benchstat measured 2.64% lower median time for copy and 7.76%
lower for compact. The ratio column takes the median of within-round
fixed over plan times. The bounds use the [mutex study](mutexes.md#reproduction)
bootstrap procedure.

A warm test build took 691 ms for the plan and 514 ms for fixed.
In a separate build-only run at 6863becc with a fresh Go cache per
test binary, builds took 5.86 s and 5.19 s. The first process including
one audited compact search took 1.64 ms and 1.85 ms respectively.
These are single observations. They exclude loading SSA and generating
source. Fixed emission alone took 0.46 ms in that run.

## Reproduction

```sh
tests='^TestFixed(Struct|Mutex(Plan)?)$'
go test -count=1 -run "$tests" .
GOFLAGS=-race go test -count=1 -run "$tests" .
CGO_ENABLED=0 GOARCH=386 go test -count=1 -run "$tests" .

out=$(mktemp -d)
GOMAXPROCS=8 SCHEDTEST_STUDY_MUTEXES=1 SCHEDTEST_STUDY_FIXED=1 \
  SCHEDTEST_STUDY_BENCH="$out" taskset -c 10-13 \
  go test -count=1 -timeout 15m -v -run '^TestCompiledBenchmarks$' .
benchstat "$out"/bench-*/plan.txt "$out"/bench-*/fixed.txt
```

For cold builds, select MethodCounter alone in the mutex benchmark
targets, set SCHEDTEST_STUDY_BUILD=1 and give each child
`go test -c` its own empty GOCACHE. Keep the driver's cache warm.

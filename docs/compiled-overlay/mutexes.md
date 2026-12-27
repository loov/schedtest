# Mutexes in typed snapshots

The fixed SSA emitter agrees with the default model and Interpret on
all 868 schedules in four [mutex scenarios](../../internal/ssac/testdata/mutex/program.go).
Two of them also have equivalent generated plans. Both meet the
[search time target](../compiled-overlay.md#5-retire-both-backends)
with copied and compact storage. Copying Reset takes 19% more bytes
per search than the plan.

## Lock state and suspension

The [emitter](../../internal/ssac/mutex.go) assigns one bit of logical
state to each captured setup mutex. It identifies sync.Mutex by its
declaration, including through type aliases. Lock suspends the actor
until the mutex is free. Unlock clears the bit and continues in the
same step. An actor can suspend while holding several locks.

For each unlock, the compiler proves the same actor acquired the lock
on every incoming path. Registering a deferred unlock consumes that
proof so a second unlock fails compilation. Every path to a join must
have the same ordered list of pending calls. The compiler
[expands those calls](../../internal/ssac/defer.go) in reverse order
on return and panic. A [deferred atomic store](atomics.md) can pause
before or after a release without a runtime defer stack. The subset excludes cross-actor releases, TryLock,
indirect calls, deferred closures and general panic unwinding.
The [scalar panic tests](control.md#panic-replay) cover the direct
deferred unlock case on a failing path.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Counter | 53 | 99 | 47 | 168 |
| Reset | 59 | 139 | 83 | 630 |
| Deferred | 30 | 44 | 17 | 40 |
| Slots | 17 | 33 | 17 | 30 |

Counter pauses between reading and writing the shared counter. Reset
saves a choice across Lock and branches before a common unlock.
Deferred holds two locks across a choice and can return early.
Slots uses Actor.Index after another actor has registered. The index
comes from the global actor slot, so the first group member gets 1.

The [graph walk](../../internal/ssac/testdata/fixed/graph.txt) checks
choices, invariants, terminal status and merges in both directions
at every prefix. For group entries it compares the model's native
replay label (inc[0]) with the compiled label. The model's Offer
returns the base name (inc). Each machine resumes with its own label.
A separate [deadlock test](../../internal/ssac/testdata/fixed/cycle.txt)
replays an opposing lock order in both directions and checks a
successful schedule.

With both old runners disabled the [tests](../../research_mutex_test.go)
check ordinary, compact with audit and exhaustive searches. They
enable Verify for partial order, dynamic order and DPOR. The
[SharedMemory tests](../../internal/ssac/testdata/mutex/program_test.go)
also check the entry reduction. Only the model supplies these extra
memory scheduling points.

## Actor assertions

The [assertion code](../../internal/ssac/assertion.go) accepts direct
Actor.Fatal and Actor.Fatalf calls. It proves that the variadic array
is private and that exactly one store to each element dominates the
call. The compiled actor keeps the original scalar values across
suspensions and boxes them only for formatting. On failure it records
the violation in the snapshot and stops the actor. Check reports
the violation before evaluating invariants.

The limit is 256 plain booleans, integers or constant strings, with
at most 1 MiB of string arguments. Fatalf takes a constant format up
to 64 KiB with simple verbs, no widths or argument indices.
[Replay tests](../../internal/ssac/testdata/fixed/assert.txt) check
the failure site, message and choices against both model modes and
ModelCompare. They exercise an empty message, a wide unsigned integer
and an argument evaluated before a step. The [delivery example](../../examples/channel/channel_test.go)
now completes all six schedules with the old runners disabled.

## Matching schedgen

The plan generator needs a named world for a mutex. The
[reference actors](../../internal/ssac/testdata/mutex/plans.go)
start with an explicit Step to match the model's registration step.
The harness generates the plans in a temporary directory and attaches
the same count check to Counter. Only comparison and plan builds
link the generated code.

The [comparison](../../internal/ssac/testdata/fixed/mutexplan.txt)
walks every transition by actor and variant. It checks the lock bit,
counter value, enabled choices, checks, terminal results and a
one-to-one mapping between state keys. It also compares search totals
with copied and audited compact storage. The plan calls a lock step
"lock mu" where the overlay uses "lock". The graph comparison therefore
establishes equivalent work without establishing label compatibility.

## Search cost

Median µs per complete search with copied states. Regions use the
hybrid overlay. Whole uses compiled operations with general storage.
Fixed uses typed snapshots.

| Scenario | Model | Regions | Whole | Plan | Fixed | Model → fixed allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Counter | 55.59 | 55.76 | 70.13 | 8.00 | 7.95 | 614 → 26 |
| Reset | 49.73 | 49.42 | 61.93 | 12.36 | 11.06 | 297 → 27 |

A separate paired series compared both storage modes. The ratio is
the median of fixed time divided by plan time within each round.
Copying was faster for Counter and rollback was faster for Reset
on both sides.

| Search | Plan µs | Fixed µs | Ratio | Upper 95% | Plan → fixed bytes | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Counter copy | 7.772 | 7.723 | 0.9892 | 1.0004 | 13,452 → 13,452 | 26 → 26 |
| Counter compact | 9.745 | 8.875 | 0.9098 | 0.9166 | 15,688 → 15,664 | 78 → 77 |
| Reset copy | 11.971 | 10.673 | 0.8872 | 0.8924 | 16,076 → 19,084 | 27 → 27 |
| Reset compact | 9.966 | 9.554 | 0.9582 | 0.9618 | 13,392 → 13,488 | 65 → 69 |

With a warm cache, building Counter and Reset took 192 and 201 ms
for fixed and 192 and 196 ms for the plans. The first check processes
took 1.6–1.9 ms. These timings exclude SSA loading and plan generation.
Cold build cost remains open.

In separate three-second profiles of fixed copies, traversal.claim
accounted for 41% and 48% of cumulative CPU samples and 71% and 84%
of allocated bytes for Counter and Reset respectively. Applying the
compiled step took under 2% of CPU samples. In compact mode growing
the visited table accounted for 48% and 57% of allocated bytes.

### Narrower program counters

A layout experiment changed the program counter type in actor groups
with at most 128 gates and no saved values or private fields. On
Reset, both smaller types saved 3,008 bytes per copied search.

| Reset copy | Median µs | Bytes | Allocations |
| --- | ---: | ---: | ---: |
| Plan | 12.28 | 16,076 | 27 |
| Original int | 10.99 | 19,084 | 27 |
| Narrow int8 | 12.65 | 16,076 | 27 |
| Word int32 | 11.07 | 16,076 | 27 |

The int32 change also affected other programs. Among six controls,
Stream, Pop and Roles took 7%, 8% and 13% longer by median. The
emitter keeps int for now.

## Reproduction

The [584 samples](mutex-samples.csv) come from linux/amd64, Go 1.27.5,
AMD Ryzen 9 9950X3D2. The matrix and paired series used e5c8c8ee.
Each ran 20 rounds, reversing binary order on alternate rounds.
Each invocation used a fresh process, a warmup and a 100 ms benchmark
target. Other tests ran on separate cores. For each one-sided upper
bound, resample 20 whole pairs with replacement 10,000 times using
Python random.Random(42).choices. Sort the median ratios and take
the 9,500th value.

The layout series used 341195a8 and the two temporary variants of
[groups.go](../../internal/ssac/groups.go) described above, with 20
rounds at 200 ms. The control series compared the original and int32
variants over 12 rounds at 100 ms. Compare within each series.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
tests='^TestFixed(Assertion|Delivery|Mutex).*SSA$'
go test -count=1 -run "$tests" .
GOFLAGS=-race go test -count=1 -run "$tests" .
GOARCH=386 go test -count=1 -run "$tests" .
export SCHEDTEST_STUDY_MUTEXES=1
out=$(mktemp -d)
SCHEDTEST_STUDY_BENCH="$out" taskset -c 0-7 go test -count=1 -v \
  -timeout 15m -run '^TestStudyBenchmarks$' .
benchstat "$out"/bench-*/{model,region,whole,plan,fixed}.txt
paired=$(mktemp -d)
SCHEDTEST_STUDY_BENCH="$paired" SCHEDTEST_STUDY_FIXED=1 \
  taskset -c 0-7 go test -count=1 -v -timeout 15m -run '^TestStudyBenchmarks$' .
benchstat "$paired"/bench-*/{plan,fixed}.txt
```

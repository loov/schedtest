# Mutexes in typed snapshots

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [scheduling points](../model.md#what-runs) for the current lock behavior.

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
until the mutex is free. In scenarios without try-locks, Unlock clears
the bit and continues in the same step. An actor can suspend while
holding several locks.

At an actor's final return, paths with different pending calls can
share a suffix of direct `Actor.Step` calls whose results go unused.
The compiler splits that suffix once per distinct defer stack. The
[Split test](../../compiled_mutex_test.go) checks the conditional
unlock over six states and both schedules. A join with phi values
or further work still requires the same ordered list of pending calls.
The compiler [expands those calls](../../internal/ssac/defer.go) in
reverse order on return and panic. At each actual release it checks
that the actor holds the mutex on every incoming path. An actor can
register a deferred unlock and still call Wait while holding the
mutex. Releasing it twice without relocking fails compilation. A [deferred atomic store](atomics.md)
can pause before or after a release without a runtime defer stack.
A direct `defer mu.Lock()` on a `sync.Mutex` can also pause during
unwinding. [TestRecoverAfterPark](../../compiled_recover_lock_test.go)
takes the mutex before recovering and returns it held to the caller.
It matches the model over 11 states, 16 transitions and seven
exhaustive schedules. DeferredAcquire reverses the order and checks
both the ordinary and recovered results. Deferred acquisitions on
`sync.RWMutex` and deferred try-locks remain unsupported, as in the
reference model. Releases of another actor's lock, indirect calls
and general panic unwinding remain open.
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

With both old runners disabled the [tests](../../compiled_mutex_test.go)
check ordinary, compact with audit and exhaustive searches. They
enable Verify for partial order, dynamic order and DPOR. The
[SharedMemory tests](../../internal/ssac/testdata/mutex/program_test.go)
also check the entry reduction. Only the model supplies these extra
memory scheduling points.

## Condition variables

Each [condition](../../internal/ssac/condition.go) needs a fixed
locker. Setup can use `sync.NewCond` or assign a record field's
`Cond.L` once. Two conditions can share a mutex. Each has its own
set of waiting actor IDs. Wait adds the actor and releases the
mutex in one step. With a plain mutex, the actor can resume once
it has been notified and the mutex is free.

With an RWMutex or its RLocker, the model runs the
[Locker methods](../../internal/libmodel/locker.go) through an
interface. A notification enables the `Cond.Wait` step. A separate
`RWMutex.Lock` or `RWMutex.RLock` step reacquires the lock. A writer
can announce itself while the readers are waiting to reacquire.
The [compiled tests](../../compiled_mutex_test.go) match every prefix
of 326 schedules with a writer and 318 with two waiting readers.
A wait with the wrong side of an RWMutex held fails at compilation.

Signal offers one variant per waiter in actor order. The set can
change between reaching Signal and resuming it. With no waiters the
only variant does nothing. Broadcast clears the entire set for that
condition. A notification never carries over to the next Wait.

The compiler accepts a single loop with a back edge immediately after
Wait. It rejects changes to mutex ownership inside the loop, reassignment
of the condition and other Locker implementations. An immutable setup
callback can pass a method expression for Wait, Signal or Broadcast.
With `SharedMemory`, loading the condition pointer, its locker and the
callback are separate steps. Each can let another actor run before
the waiter joins the wait list.

An atomic access, shared read or Signal can require a pause before
Wait or Broadcast. For a nonblocking receive before Wait, the default
arm needs a pause. An empty closed receive can proceed immediately.
The [SelectWait fixture](../../internal/ssac/testdata/mutex/condition.go)
checks both paths over eight ordinary schedules and 128 with
`SharedMemory`. The compiler rejects other joins where it cannot
decide whether the actor needs to pause.

The [litmus tests](../../internal/modeltest/litmus_test.go) contain
two examples. One stores an atomic flag before Wait. A competing actor
can observe the flag while the waiter still holds the lock. The other
unlocks before Broadcast. Another actor can start waiting in that gap.
Fusing either pair would lose a failing schedule. The guarded package
reproduces both failures with default and shared memory scheduling,
including partial order, dynamic order, DPOR and automatic selection.

The [tests](../../compiled_mutex_test.go) compare every prefix of
679 schedules with the default model and Interpret. Signals passes
the condition through a generic helper. Recheck can wake up before
the predicate holds. Distinct checks that a signal on one condition
leaves the other waiters asleep.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Signals | 52 | 98 | 47 | 280 |
| Broadcast | 33 | 66 | 34 | 156 |
| Recheck | 17 | 25 | 9 | 14 |
| Distinct | 38 | 77 | 40 | 168 |
| FreshLoop | 8 | 12 | 5 | 6 |
| TestSignalAndBroadcast | 7 | 10 | 4 | 4 |
| TestWaiterSets | 28 | 52 | 25 | 50 |
| TestSignalInSetup | 2 | 2 | 1 | 1 |

The [failure tests](../../internal/ssac/testdata/fixed/condreplay.txt)
replay a lost notification, a panic after reacquisition and a channel
handoff after Broadcast. They check the cause and choices, including
minimized schedules. The model still supplies the wait graph and
the event history used in the original diagnostic tests.

## Reader and writer locks

The [survey](results.md#how-many-setups-can-use-typed-snapshots) at
459d2046 stopped at sync.RWMutex in 24 single-parameter setups and
six setups with inputs. This counts the first rejection only. Several
also use interface methods, try-locks or releases by another actor.

The [model](../../model_sync.go) distinguishes a writer arriving at
Lock from a writer announcing itself to readers. Consider two
[scenarios](../../internal/modeltest/semantics_test.go) with direct
calls and releases by the acquiring actor.

* In fusedWriter, replay `0,0,1,1,1,0,1,0`. After actor 0 publishes
  the flag it reaches Lock. Actor 1 can still observe the flag, take
  the read lock and see zero. Actor 0 then announces itself and must
  wait for actor 1 to release the read lock.
* In queuedWriters, replay `2,2,0,1,0,2,0,0,1`. Both writers reach
  Lock while actor 2 holds the read lock. Either writer can announce
  itself. Once actor 0 does so, actor 2 is the only enabled actor.
  After the reader releases, only actor 0 can take the write lock.

The [compiled snapshot](../../internal/ssac/mutex.go) stores a reader
count and a writer field per RWMutex. Zero means no writer, a positive
value identifies the announced actor and -1 means exclusive ownership.
The announcement changes which actors can run even when the reader
count stays the same. The writer stays at the same Lock with its
[saved values and addresses](../../internal/ssac/testdata/boundary/rwframe_test.go)
until the last reader releases.
The [uncontended case](../../internal/modeltest/sync_test.go) needs only
two steps including entry. A writer finding no readers takes the lock
in the announcement step.

These are reference counts for the existing model on linux/amd64.
Compile each setup with the default ModelConfig and with Interpret.
Both gave the same States, Steps and Runs under default options and
the same Runs under Exhaustive. The last column repeats the exhaustive
search with SharedMemory. The typed emitter matches the default graph
and exhaustive count in all five rows. The third needs a choice of
reader when releasing a [setup lock](#locks-acquired-in-setup).
The last two pass a bound method to a
[setup helper](setup.md#registering-actors-through-helpers).

| Setup | States | Steps | Runs | Exhaustive | SharedMemory exhaustive |
| --- | ---: | ---: | ---: | ---: | ---: |
| fusedWriter | 17 | 25 | 9 | 16 | 24 |
| queuedWriters | 60 | 109 | 51 | 224 | 494 |
| tryBehindWriter | 143 | 310 | 168 | 17,945 | 17,945 |
| fusedWriteUnlock | 20 | 29 | 11 | 23 | 65 |
| fusedReadUnlock | 24 | 35 | 13 | 31 | 85 |

The [agreement tests](../../compiled_rwmutex_test.go) compare every
prefix and both directions of state merging across 865 schedules.
In addition to the first two rows, these cover the uncontended writer
(1 schedule), the writer in TestDependencies (6), grouped readers
(576), a mixed lock setup with a generic helper (21) and nested read
locks (21). The [deadlock test](../../internal/ssac/testdata/fixed/rwreplay.txt)
also replays a writer announcing itself between two read locks by
one actor. The second read blocks behind the writer, which in turn
needs the first read lock released.

The compiler tracks the minimum read depth on incoming paths. Each
release must match a local acquisition or the single acquisition
in setup. Symmetric lanes remain open. Renumbering workers would
also have to update announced writer IDs and reader ownership.

An [immutable Locker](../../internal/ssac/testdata/rwmutex/program.go)
can be captured from setup or created inside an actor. A call through
a helper and a deferred unlock use the same underlying mutex.
`SharedMemory` still schedules reads of captured interface variables.
The reader and writer using a generic helper have ten ordinary
schedules and 406 with captured lockers under shared memory.
Two calls to the same setup helper can capture different mutexes.

## Locks acquired in setup

The compiler accepts one direct Lock or RLock per setup lock. The
constructor starts the lock in that state, even for actors registered
before the acquisition. An actor can release the setup lock directly
or with a defer. The compiler checks that only one actor can do so,
and that no path reaching that release has already released it.
An actor can still take and release its own locks.

The first eight [agreement cases](../../compiled_setup_lock_test.go)
cover 198 exhaustive schedules including the single release in
[rwmutex.Setup](../../compiled_rwmutex_test.go). In TestAnnouncedWriter,
the actor releasing a setup read lock can take another read lock
first. It releases its own lock before the one from setup. In the
last case of TestWriterMutexWindows, a reader can enter while the
actor releasing the setup write lock still holds the writer mutex.

The model tracks holders when a package declares a lock order.
In tryBehindWriter, another actor can hold a read lock at the time
of the setup release. If the releasing actor has no read lock of
its own and the total exceeds one, the model offers a choice of
reader. This can happen even after an earlier pause at the same
RUnlock. The [compiled snapshot](../../internal/ssac/reader.go)
keeps the two pauses distinct and records the read depth per actor
only for locks that need it.

The [owner tests](../../internal/ssac/testdata/readerowner/program_test.go)
let another reader enter while the release waits. Each current
holder supplies one choice in actor order, regardless of its depth.
The setup lock and any locks left held by finished actors supply
one anonymous choice together. A reader returning without releasing
its lock can therefore change the choices without changing the total.
The compiler counts this as a write to the lock for reductions.

The graph comparisons cover all 17,945 schedules of tryBehindWriter
and 1,052 schedules in five additional scenarios. These include
nested deferred releases and a store that lets another actor run
before the setup release even without a try-lock.

## Try-locks

The [emitter](../../internal/ssac/trylock.go) supports direct calls
to Mutex.TryLock, RWMutex.TryLock and RWMutex.TryRLock. An actor
can unlock after testing the result in the same expanded block.
Only the successful branch proves ownership. An intervening operation
on the same lock invalidates that proof.

A try-lock anywhere in the scenario lets the model pause before an
unlock if the actor has already performed an observable action in
that step. The [analysis tests](../../compiled_lock_analysis_test.go)
include a setup loop that skips a registration containing a try-lock.
The compiler uses the same flags as the model, which analyzes the
whole loop before setup runs.

After a choice, reading a channel's length allows a pause before
Unlock. Reading its capacity leaves both in
the same step. The compiler saves the frame at a possible pause and
includes the effects of an immediate release in the access mask of
the preceding step.

With RWMutex.TryLock, a writer can hold the internal writer mutex
while readers can still enter. The snapshot records the actor ID
and whether the writer is acquiring or releasing that mutex. A
failed attempt that found readers must still release it. Another
writer can observe both intervals.

The [agreement tests](../../compiled_trylock_test.go) cover 987
schedules across six scenarios, including a failed write attempt
and two deferred releases after a choice. Three single-actor tests
add one schedule each. The [litmus replay](../../internal/ssac/testdata/fixed/tryreplay.txt)
checks that moving an unlock past a try changes the outcome. The
[test boundary](../../internal/ssac/testdata/boundary/trylock_test.go)
also explores 44 schedules per input with a reader and a writer.

A competing try-lock can observe a plain mutex acquired by Lock or
reacquired by Wait. [WaitReady](../../internal/ssac/testdata/trylock/program.go)
checks all 504 ordinary schedules and 1,441 shared memory schedules.
The interpreter remembers the first use of a condition to detect
illegal copies. The compiled setup cannot copy the condition and
merges two pairs of states, four with shared memory. Every prefix
still offers the same choices.

[Shared memory history](../../internal/ssac/testdata/fixed/tryhistory.txt)
records successful acquisition. A failed try or an internal writer
reservation leaves the acquisition history unchanged. A reader can
still take the lock while a writer holds its reservation.

The compiler rejects try-locks combined with RWMutex conditions or
symmetric lanes. An actor with an observable release cannot also
transfer a value through a channel. A resumed handoff can start a
fresh step without an action, which changes when an unlock can pause.

## Actor assertions

The [assertion code](../../internal/ssac/assertion.go) accepts direct
Actor.Fatal and Actor.Fatalf calls. It proves that the variadic array
is private and that exactly one store to each element dominates the
call. The compiled actor keeps the original scalar values across
suspensions and boxes them only for formatting. On failure it records
the violation in the snapshot and stops the actor. Check reports
the violation before evaluating invariants.

The limit is 256 booleans, integers or bounded strings, with at
most 1 MiB of string arguments. Fatalf takes a constant format up
to 64 KiB with simple verbs, no widths or argument indices.
[Replay tests](../../internal/ssac/testdata/fixed/assert.txt) check
the failure site, message and choices against both model modes and
ModelCompare. They exercise an empty message, a wide unsigned integer
and an argument evaluated before a step. The [delivery example](../../examples/channel/channel_test.go)
now completes all six schedules with the old runners disabled.

The [formatter](../../internal/ssac/format.go) can evaluate
`fmt.Sprintf` on a private argument list. A format can come from
a constant or a constant index into a private literal. The compiler
bounds nested results and keeps concrete types for method-free
package-level scalar constants and `syscall.Errno`. A pause while
evaluating arguments preserves earlier values. A later pause preserves
the resulting string.

The [format tests](../../compiled_format_test.go) compare failure
messages and schedules and check quoted Unicode and NUL bytes.
Two cases in TestGoBehavior need the name of a concrete type in Go's
diagnostic for a mismatched verb or extra argument. Both layouts
match native Go in these cases. The managed model uses the dynamic
type name for a plain mismatched verb and for extra arguments.

Repeated string additions can turn even a small result into a large
allocation. Setup, actors and invariants check the combined length
before concatenating. A result over 64 MiB produces a Limitation.
The [regression test](../../internal/ssac/testdata/boundary/text_test.go)
also checks an inlined helper and compact rollback with audit enabled.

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

## Reader search cost

The [reader series](reader-samples.csv) compares the interpreter
(`ModelConfig{Interpret: true}`) with the typed snapshot machine
(`machineSSA()`). Both use copied states. On tryBehindWriter each
search visited 143 states in 310 steps. On fusedReadUnlock each
visited 24 states in 35 steps. These scenarios have no schedgen plan
in the comparison.

| Search | Interpreter µs | Fixed µs | Ratio | Upper 95% | Interpreter → fixed bytes | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| tryBehindWriter | 262.220 | 27.519 | 0.1054 | 0.1064 | 407,076 → 46,861 | 2,190 → 30 |
| fusedReadUnlock | 27.131 | 3.614 | 0.1331 | 0.1342 | 43,920 → 7,436 | 288 → 24 |

Time, bytes and allocations are medians per complete search. Benchstat
reported p < 0.001 for each difference. The ratios use fixed time
divided by interpreter time within each round and the
[bootstrap procedure](#reproduction) from the plan comparison.
The 80 samples used the benchmark code from de31d037 on
linux/amd64, Go 1.27.5, AMD Ryzen 9 9950X3D2. The harness reversed
the order of four binaries on alternate rounds. Each sample ran in a
fresh process with one warmup search and a 100 ms benchmark target.
Timing excludes compilation, process startup and the warmup.

```sh
out=$(mktemp -d)
GOMAXPROCS=4 GOMEMLIMIT=4GiB SCHEDTEST_STUDY_READERS=1 \
  SCHEDTEST_STUDY_BENCH="$out" taskset -c 8-11 go test -count=1 -v \
  -timeout 15m -run '^TestCompiledBenchmarks$' .
benchstat "$out"/bench-*/{interpret,fixed}.txt
```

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
tests='^Test(Fixed(Assertion|Condition|Delivery|Mutex|RWMutex|ReaderOwner|SetupLock|SetupHelper|TryLock).*|Compiled(SharedConditions|Lockers|SharedTryLock|TryLockHistory))$'
go test -count=1 -run "$tests" .
GOFLAGS=-race go test -count=1 -run "$tests" .
GOARCH=386 go test -count=1 -run "$tests" .
export SCHEDTEST_STUDY_MUTEXES=1
out=$(mktemp -d)
SCHEDTEST_STUDY_BENCH="$out" taskset -c 0-7 go test -count=1 -v \
  -timeout 15m -run '^TestCompiledBenchmarks$' .
benchstat "$out"/bench-*/{model,region,whole,plan,fixed}.txt
paired=$(mktemp -d)
SCHEDTEST_STUDY_BENCH="$paired" SCHEDTEST_STUDY_FIXED=1 \
  taskset -c 0-7 go test -count=1 -v -timeout 15m -run '^TestCompiledBenchmarks$' .
benchstat "$paired"/bench-*/{plan,fixed}.txt
```

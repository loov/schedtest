# Symmetry for workers with private slice elements

> [Historical compiler study](../compiled-overlay.md#research-archive).
> For current guidance, see [indexed slices](../performance.md#indexed-slices).

The [fixed emitter](../../internal/ssac/lanes.go) can compile nine of
the 101 multi-block setups that declare lanes directly in
internal/modeltest. The [survey](results.md#how-many-setups-can-use-typed-snapshots)
also includes 32 setups that declare lanes through a helper.

## What makes a worker interchangeable

The compiler accepts one contiguous range of 2 to 64 workers with
one or more full, disjoint slices of scalars or records. It resolves
Lanes and InferLanes by Go object identity. For consecutive registrations it
checks that the only varying capture is an immutable int index starting
at zero. A named int or alias can serve as the index. A group starting
at actor zero can instead use Actor.Index with explicit declarations.

For direct access, each index must go into an address calculation
for one of the declared slices. The worker may follow field addresses within
that element, then load or store a scalar or use a private mutex.
Other actors and invariants can see shared scalars, and actors can use
shared mutexes and channels. With explicit Lanes, another actor can
[read a scalar column](#readers-outside-the-worker-group).
The compiler rejects an escaping index, a pointer saved elsewhere,
slice reassignment, a partial view or a second name for the same
backing. The [negative cases](../../internal/ssac/testdata/lanes/program.go)
also exercise helpers, generic calls and nested closures.

A worker row holds the continuation and the current value of each
private slot. A pause replaces the continuation. Returning clears the
saved registers but preserves the slots. The visited key sorts a copy
of these rows, leaving replay order intact. A choice is redundant only
when an earlier worker has an identical row. Workers with different
initial slot values can become interchangeable after overwriting them.
Keeping the original values in the key would miss four merges in Shapes.

## Readers outside the worker group

A reader can load a fixed position of the same full scalar slice
captured by the workers. The [compiler](../../internal/ssac/laneobserver.go)
resolves each subscript after substituting helper arguments. Position
zero names the first worker even if a reader registered first. Taking
the address before a pause and dereferencing it later reads the value
at the later step. The reader cannot write through the address, pass
it on or rebind the slice.

The visited key keeps the original worker order whenever a position
can affect the result. Every worker remains a candidate. The reduction
mask assigns a bit to each row after the shared fields. Each worker
claims a write to its row and the reader claims all rows it can read.
If the bits do not fit, search treats access as unknown. Compact
rollback already journals each worker's slots with its frame.

A sum allows sorting when it uses every row of one integer column
exactly once. Only loads and additions may occur between the first
read and the final addition. A second use of a load or partial result
keeps the original order.

A [range loop](../../internal/ssac/lanerange.go) in a helper reads the
packed column directly. It can sum the elements, add a fixed increment
for each match against an integer literal, report whether any element
matches or take a maximum starting at zero. The maximum can also use
a package variable if the reader resets it before the loop and updates
only that variable.
The compiler checks every back edge and keeps surrounding locks in
place. The access mask covers the entire column even for early exits.

A bounded outer loop can repeat the read. The compiler counts the
inner loop's work on each trip against the instruction budget.
[RepeatedRange](../../internal/ssac/testdata/laneobserver/fold.go)
checks all 66 schedules when a worker can change the sum between
two choices. RangeBudget would exceed the budget before its first
choice and fails at compile time.

For a [position-dependent scan](../../internal/ssac/laneordered.go),
the compiler keeps the original branches and worker order. It reads
the packed row at the current loop index. The loop condition must
bound the index by the length of the same column or by that length
divided by a positive integer constant. Each path back to the test
must advance the index by one. Several continue statements share a
single trip count. A caller can hold the mutex throughout the scan.
Locks, pauses, writes to slots and escaping element addresses inside
the loop stop compilation.

[OrderedRead](../../internal/ssac/testdata/laneobserver/ordered.go)
treats the three slots as binary digits. If only the first worker
has written, the reader saves four across a pause. If only the last
has written, it saves one. The [test](../../compiled_lane_order_test.go)
compares all 330 schedules against both model modes. It also checks
ten readers in TestLaneKept on schedules where a worker writes
before or after the read. The later write must reproduce the same
failure on replay.

The [reader tests](../../compiled_lane_observer_test.go) compare each
prefix and both state partitions. Repeated indices, mixed columns,
an intervening Step and reuse of a single load each prevent swaps.
The [Run case](../../internal/ssac/testdata/laneobserver/program_test.go)
checks that a late write cannot change a choice already on offer.

With Symmetry and Verify, the compiled machine replays adjacent
worker swaps independently of its key and representative checks.
This catches an invalid declaration even when the key keeps every
position distinct. In each rejected case, the overlay and both model
modes identify the same pair. Direct changes state identity and
Callback changes the enabled choices. With Symmetry alone both cases still
visit 13 states in 25 steps. Replacing a callback on the public
machine preserves the swap check.

The model can try a swap and restart when it later discovers a saved
pointer. In TestLaneReferences the model takes 23 steps with symmetry.
The overlay keeps worker order from entry and takes 20. Both visit 11
states. The test compares the full graph across all 12 schedules.

The [shared-memory checks](../../internal/ssac/testdata/laneobserver/shared_test.go)
also exercise the reference model. With three workers, SumThree has
1,349 states and 6,966,141,000 schedules. An exhaustive Verify run
timed out. The test counts paths through the acyclic graph once per
state and compares terminal sets for every reduction. It compares all
reached states for the reductions that preserve them. The same check
covers 525,525 schedules for CountZero, 3,280,410 for RepeatedRange
and 2,804,092,200 for OrderedRead.
The two-worker Direct, Callback and Sum cases run each reduction under
Verify.

The overlay still uses ordinary scheduling. Under SharedMemory a
worker can change a slot during a scan. For CountZero the reference
model then rejects the swap of actors 1 and 2 under Symmetry and
Verify. With ordinary scheduling the scan runs in one step and the
swap passes.

## Callbacks in workers

With explicit Lanes, a [setup helper](setup.md#registering-actors-through-helpers)
can register workers that pass their index and a full scalar column
to a known callback. The [compiler](../../internal/ssac/lanecallback.go)
checks every use of both arguments. It resolves `slots[i]` and
`slots[i:i+1:i+1][0]` to the same private slot. Integer conversions
preserve the index because the largest worker number is 63. A guard
such as `int(i) >= len(slots)` is false for every worker.

A [local pointer or copied struct](../../internal/ssac/lanealias.go)
can carry an index or slot address. Each local or field must have a
single initialization in the entry block. A whole struct copy requires
every field to be initialized. A helper returning a slot address can
only index the given column with the worker's index. The
[tests](../../compiled_lane_alias_test.go) cover a generic helper and
copies used on either side of a choice between two columns.

With exactly two workers, swapping them preserves the relationship
between a worker and its peer. Explicit Lanes can read or write the
other row using `1-i`, `i^1` or `(i+1)%2`. Access masks name the
affected row. A saved peer index or pointer keeps the two rows
distinct until its last use. Undo must restore the changed row even
when a different worker took the step. The [peer tests](../../compiled_lane_peer_test.go)
cover pauses, loops, an earlier actor outside the group, two columns
and a pointer to the worker index.

The compiler rejects a comparison that singles out a worker, an
escaping element address or a slice with worker-dependent capacity.
InferLanes requires direct indexing in the original worker. Expanding
the callback cannot satisfy that requirement.

The [two-column test](../../internal/ssac/testdata/lanes/callback.go)
passes a different column to the same generic function on each arm
of a choice. The returned value must still match the selected column
after a pause. The [Run check](../../internal/ssac/testdata/lanes/program_test.go)
steps each worker through entry, compares the canonical keys and
checks all 80 schedules as well as compact search with symmetry.

## Workers waiting on channels

A worker may have a pending send or a value from a peer, even if its
continuation and private slots match another worker's. The canonical
key sorts the worker and its [wait entry](channels.md) together. The
comparison includes the operation, selected case, completion and
receive flags, and all send or delivery values. The representative
check also requires identical wait entries. The live wait table stays
in actor order so a variant still identifies the same peer on replay.

Swapping two waiting receivers can change a sender's variant number
even when the sender is outside the worker group. Verify matches each
transfer by its case, the peer after the swap and the peer's case.
The [Run checks](../../internal/ssac/testdata/lanes/program_test.go)
exercise that mapping with typed snapshots and public state IDs.

The [channel cases](../../internal/ssac/testdata/lanes/channels.go)
cover an empty buffer with two waiting receivers, a full buffer with
a waiting sender, an unbuffered channel with workers starting at
actor one and two receive cases on the same channel. CloseAfterSend
checks that only one worker gets a successful receive when both
get zero. The compiler rejects workers that each close the channel.

## Records and private locks

The compiler reuses the [setup record layout](../../internal/ssac/record.go)
for each array element. This gives initialized fields, including nested
struct literals, the same meaning as in a standalone setup variable.
It flattens the scalar fields into the worker row before assigning
journal parts. An address such as `&rows[i].count.value` becomes a
field number. The worker can use the address after a pause because
the compiler resolves it against the current row on every resume.

The [record cases](../../internal/ssac/testdata/lanes/records.go) include
a type alias, a generic field and a mixture of scalar and record slices.
The compiler rejects passing a field address to a helper, closing over
the pointer or publishing it to another worker. External structs and
types with implicit contracts remain unsupported.

A [record comparison](../../internal/ssac/lanecompare.go) can compare
a row with a local literal of the same type, including through two
interface conversions. Both operands must have a single use in the
comparison. The fields must be nonblank scalars. The compiler keeps
the literal's scalar values live across any pauses while evaluating
the remaining fields. It reads the row at comparison time only after
proving that no store changes the record between the load and the
comparison in that block. Other workers cannot reach the row. General
record copies in an actor remain unsupported.

A private sync.Mutex can only be used by its own worker. Each Lock
must have a matching Unlock on that field in the same basic block.
The compiler checks this independently for every field. It rejects
a second acquisition while held, a release without an acquisition,
conditional pairs across blocks, TryLock and deferred release. The
worker pauses at Lock. When it resumes the lock is available, since
no other worker can hold it. The program counter determines whether
the lock is held, even if a step occurs between the calls. This saves
a lock bit and keeps raw addresses out of the symmetry key. A shared
mutex still tracks its lock bit and can block a worker.

## Checks against the model and schedgen

The [tests](../../compiled_lane_test.go) first run the compiled search
with the old runners guarded. A second build walks the full graph with
the optimized and interpreted models in turn. It compares all offers,
successors, representative actors and the partitions of both the full
and canonical state keys in both directions for the cases below.
Counts follow Stats and exclude the initial state.

| Scenario | Full states | Full steps | Symmetric states | Symmetric steps |
| --- | ---: | ---: | ---: | ---: |
| Direct and Callback readers, each | 13 | 25 | 13 | 25 |
| Sum and ReverseSum, each | 15 | 31 | 11 | 20 |
| SumThree and RangeSum, each | 35 | 94 | 17 | 36 |
| OrderedRead, three binary digits | 69 | 203 | 69 | 203 |
| ContinuePaths, three early continues | 27 | 68 | 27 | 68 |
| FirstIndex and SkipRange, each | 13 | 25 | 13 | 25 |
| CountRecords, compare to running count | 14 | 28 | 14 | 28 |
| ByTwo, add two per match | 15 | 36 | 11 | 24 |
| RepeatedRange, sum before each choice | 23 | 50 | 17 | 33 |
| CountZero, generic helper | 15 | 37 | 11 | 24 |
| TestLaneKept, three complete sums and count, each | 155 | 370 | 90 | 195 |
| TestLaneKept, any and largest, each | 154 | 369 | 89 | 194 |
| TestLaneKept, largest in memory | 165 | 379 | 95 | 199 |
| Pairs, two columns and a saved local | 143 | 264 | 77 | 132 |
| Shapes, unequal initial slots | 63 | 144 | 35 | 75 |
| Offset, another actor before the workers | 37 | 53 | 22 | 28 |
| Group, explicit Actor.Index | 26 | 54 | 9 | 12 |
| Helper loop with two workers | 3 | 4 | 2 | 2 |
| Callback, IndirectIndex and CopiedSlot, each | 35 | 60 | 20 | 30 |
| TestLanesIndexUses, eight callbacks, each | 18 | 28 | 10 | 14 |
| PeerOffset | 47 | 112 | 25 | 57 |
| PeerColumns and PeerPointer, each | 24 | 50 | 14 | 25 |
| TestInferLanes, first setup | 8 | 12 | 5 | 6 |
| TestLaneWalkMatchesPersistentStates | 211 | 350 | 112 | 175 |
| TestIndependentEntry | 26 | 54 | 9 | 12 |
| TestCachedWalk | 624 | 2,000 | 69 | 140 |
| Records, nested address across a pause | 143 | 264 | 77 | 132 |
| InitialFields, mixed slices | 8 | 12 | 8 | 12 |
| InferredFields, loop | 15 | 24 | 9 | 12 |
| FieldGroup, explicit Actor.Index | 35 | 60 | 20 | 30 |
| Receive, two buffered values | 39 | 80 | 23 | 44 |
| Send, chosen values and one buffer slot | 124 | 274 | 73 | 145 |
| Rendezvous, workers at an offset | 31 | 56 | 17 | 30 |
| Select, duplicate receive cases | 79 | 144 | 41 | 75 |
| CloseAfterSend, zero with and without ok | 35 | 70 | 21 | 39 |
| ComparedLoop, literal in a loop | 48 | 98 | 27 | 49 |
| TestOperandOrderLanes, first setup | 143 | 352 | 81 | 184 |
| PrivateLock, pause while held | 15 | 24 | 9 | 12 |
| NestedLocks, shared and private | 23 | 36 | 13 | 18 |
| TestLaneMutexKey | 215 | 540 | 55 | 105 |
| Collect, LockedCollect and CallbackCollect, each | 1,124 | 4,000 | 125 | 280 |

In [Compared](../../internal/ssac/testdata/lanes/compare.go) the model
keeps the contents of a temporary literal at the next Step. The overlay
discards them after the comparison. The full graph goes from 80 states
and 198 steps to 48 and 126. With symmetry the counts go from 44 and
99 to 27 and 63. The test visits every model state, checks its offers
and successors against the overlay and verifies that the overlay
preserves every merge made by the model. This checks both sides of
each extra merge even when several choices yield the same result.

TestEntryDependency, TestLaneReadConflict and HandoffPanic reproduce
the same panics and choice sequences on replay in both directions,
including the model's comparison mode. HandoffPanic covers a direct
receive, a delivery by the sender and a sender choosing the second
waiting worker. The Two, Callback, InferredFields, PrivateLock and Receive
fixtures check SharedMemory with each reduction under Verify. An
earlier shared-memory run timed out on Offset after three minutes
across the fixtures. The overlay still uses ordinary scheduling.

Of the remaining 92 setups with direct declarations, 30 first stop
on an unsupported shared type and seven on an index other than a
direct access to the worker's own element. Some intentionally misuse
lanes. The two remaining cases of TestOperandOrderLanes first stop
on a shared function value and on another actor writing to the
record column, respectively.

## Matching the generated plan

In Collect, four workers each choose zero or one, pause, then add
their contribution to a shared sum. The [schedgen source](../../internal/ssac/testdata/lanes/plans.go)
uses a local for the contribution and an initial step for registration.
The overlay compiles an indexed slice whose slot the worker clears
after adding it. The [comparison](../../internal/ssac/testdata/fixed/laneplan.txt)
checks every slot against the corresponding local, the sum, all 4,000
transitions, the state classes and representative actors. Both searches
check compact rollback under Audit.

CallbackCollect passes a function literal to a helper that registers
the same four workers. Each worker calls it after the pause to read
and clear its contribution. The same comparison checks its search
against the Collect plan.

A separate array initially cost 33% more than the plan in full compact
search. CPU profiles attributed 24% of that search to array refresh.
Saving each slot with its worker removed the array journal and cut the
median from 367.3 to 274.0 microseconds, a 25.4% reduction. Allocations
fell from 101 to 92. The table gives benchstat medians in microseconds,
paired worker-row to plan ratios and one-sided upper 95% bounds. The
last column gives bytes and allocations per search for both the plan
and the worker rows.

| Search | Plan | Array | Worker rows | Ratio | Upper | B / allocs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Full copy | 288.6 | 301.3 | 297.8 | 1.030 | 1.038 | 366,492 / 39 |
| Full compact | 275.5 | 367.3 | 274.0 | 0.993 | 1.001 | 135,976 / 92 |
| Symmetric copy | 366.8 | 382.9 | 368.7 | 1.008 | 1.010 | 215,804 / 82 |
| Symmetric compact | 387.9 | 420.5 | 389.0 | 1.000 | 1.011 | 193,048 / 138 |

All four upper bounds fit the [study tolerance](../compiled-overlay.md#5-retire-both-backends).
Full copy was still 3.2% slower than the plan by benchstat. Both
backends ran fastest with full compact search. Although symmetry cut
reported steps from 4,000 to 280, the post-search symmetry check took
about 89% of sampled CPU time in both symmetric copy profiles. This
small graph gives no timing guarantee for larger worker pools.

One cold child build per variant took 7.61 s for the plan and 7.41 s
for the overlay with empty Go caches and eight logical CPUs. These
exclude source generation. The first process including an audited
symmetric compact search took 2.15 ms and 2.36 ms respectively.

## Callback comparison

The [160 samples](callback-samples.csv) compare CallbackCollect with
the Collect plan at d10bd821. Times are medians in microseconds per
search. The ratio is the median of the compiled time divided by the
plan time within each round. The last column applies to both machines.

| Search | Plan | Callback | Ratio | Upper 95% | B / allocs |
| --- | ---: | ---: | ---: | ---: | ---: |
| Full copy | 268.9 | 269.2 | 1.0013 | 1.0027 | 366,492 / 39 |
| Full compact | 255.6 | 251.5 | 0.9781 | 0.9877 | 135,976 / 92 |
| Symmetric copy | 339.7 | 340.7 | 1.0019 | 1.0038 | 215,804 / 82 |
| Symmetric compact | 357.2 | 357.2 | 1.0005 | 1.0013 | 193,048 / 138 |

All four upper bounds meet the [study tolerance](../compiled-overlay.md#5-retire-both-backends)
for this workload. Full compact was fastest on both machines. Benchstat
measured a 1.60% saving there (p < 0.001) and a 0.29% slowdown for
symmetric copy (p = 0.001). The other two differences were inconclusive.
Step counts, bytes and allocations matched in every sample.

With an empty Go build cache per child, one build took 9.34 s for the
plan and 8.98 s for the compiled callback. The first process including
an audited symmetric compact search took 2.30 ms and 2.40 ms respectively.
The builds used GOMAXPROCS=6 and excluded source loading and generation.
Other tests ran concurrently, so these one-off costs are approximate.

## Private record comparison

LockedCollect holds each worker's contribution in a nested field.
The worker pauses at Lock before adding to the shared sum. Its lock
is private and always available, so the reference plan uses a step
named lock. The [comparison](../../internal/ssac/testdata/fixed/laneplan.txt)
checks all 4,000 transitions, including labels, variants, saved values
and representative choices. Both machines visit 125 states and take
280 steps with symmetry.

The first full copy series put the overlay 4.25% behind schedgen.
The emitter installed a Check callback even for machines with no
invariants, actor assertions or modeled panics. The search copied
the snapshot into that callback on every step. A separate control
series cleared just that callback. The median fell from 284.5 to
273.8 microseconds against the plan's 273.2.

The emitter now leaves Check unset in these machines. The final
paired series compares the plan, the original overlay and the
revised overlay in microseconds per search. Ratios compare revised
to plan within each round. The upper bound uses the same one-sided
95% bootstrap as the scalar study.

| Search | Plan | Original | Revised | Ratio | Upper | B / allocs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Full copy | 282.9 | 294.5 | 282.6 | 0.998 | 1.011 | 366,492 / 39 |
| Full compact | 277.5 | 268.4 | 264.4 | 0.957 | 0.961 | 135,976 / 92 |
| Symmetric copy | 361.7 | 360.7 | 360.3 | 0.997 | 1.001 | 215,804 / 82 |
| Symmetric compact | 380.7 | 383.3 | 377.7 | 0.994 | 1.000 | 193,048 / 138 |

Benchstat measured a 4.04% reduction in full copy time from the
original to the revised overlay. All four upper bounds fit the
study tolerance. Each search allocated the same bytes and objects
on all three machines. In separate four-second full copy profiles,
map lookup accounted for 28% of sampled CPU time in the revised
overlay. The traversal's claim method accounted for about 99% of
allocated bytes in both the plan and the overlay.

One cold child build per variant with eight logical CPUs and separate
empty Go caches took 7.75 s for the plan and 7.79 s for the revised
overlay. The first process, including an audited symmetric compact
search, took 2.62 ms and 3.06 ms respectively. Other test jobs were
running during these observations.

## Buffered channel costs

The [160 samples](lane-channel-samples.csv) compare repeated searches
on the same source with the default optimized model and the fixed
overlay. Each uses copied snapshots. Both backends visit the same
graphs for these two fixtures. Neither has a matching schedgen plan.
The table shows benchstat medians per search. Times are in microseconds.
The last two columns give model and overlay values in that order.

| Search | Steps | Model | Overlay | Time change | Bytes | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Receive, full | 80 | 42.75 | 11.74 | −72.54% | 10,356 / 18,700 | 195 / 25 |
| Receive, symmetric | 44 | 121.78 | 27.50 | −77.42% | 41,784 / 23,980 | 436 / 118 |
| Send, full | 274 | 233.73 | 38.15 | −83.68% | 162,692 / 68,620 | 1,728 / 30 |
| Send, symmetric | 145 | 492.84 | 83.87 | −82.98% | 271,072 / 83,948 | 2,623 / 272 |

All four time differences had p < 0.001 across 20 samples per backend.
The overlay made fewer allocations in all four cases. Full Receive
allocated **81% more bytes**. A separate allocation profile attributed
83% of its bytes to inserting keys in the [visited map](../../machine.go).
For full Send, claiming states took 64% of sampled CPU time and 94%
of allocated bytes. The next place to look for savings is the size
and storage of the visited keys.

Symmetry took longer on both small examples despite cutting the step
counts. In symmetric Send the [post-search check](../../symmetry.go)
took 72% of sampled overlay CPU time. The channel transfer enumeration
accounted for about 7%. Keep that check enabled when comparing the
cost of complete searches.

The emitted files used 8,892 bytes for Receive and 9,712 for Send.
The fixed test binaries were 565 KB larger than the corresponding model
binaries. The table excludes emission, build and first-run costs.

## Reproduction

```sh
go test -count=1 -run '^TestFixedLane.*$' .
out=$(mktemp -d)
SCHEDTEST_STUDY_LANES=1 SCHEDTEST_STUDY_FIXED=1 SCHEDTEST_STUDY_BUILD=1 \
  SCHEDTEST_STUDY_BENCH="$out" go test -count=1 -v -run '^TestCompiledBenchmarks$' .
```

The [240 samples](lane-samples.csv) use Go 1.27.5 on linux/amd64,
AMD Ryzen 9 9950X3D2. Build the array binary at 38fec628 and the plan
and worker rows at 06404cc0. From internal/ssac/testdata/lanes, run
each binary with GOMAXPROCS=1 pinned to CPU 12. Alternate plan, array,
packed and the reverse order for 20 rounds in fresh processes.

```sh
-test.run='^$' -test.bench='^BenchmarkStudyCollect$' -test.benchmem -test.benchtime=200ms
```

The [460 record samples](record-samples.csv) cover three series.
Use SCHEDTEST_STUDY_LANES=records with the same CPU, GOMAXPROCS
and flags, changing the filter to `-test.bench=^BenchmarkStudyLockedCollect$`.
Run the following binaries in order and reverse the order on alternate
rounds for 20 rounds per series.

* Baseline uses plan and original at 078f6adc.
* Control uses plan, original and a copy of original with
  `m.Check = nil` after construction. Select full/copy only.
* Paired uses plan, original and fixed. Build original at 078f6adc
  and both other binaries at 35337821.

Use benchstat and the [paired bootstrap](mutexes.md#reproduction).
Profile full/compact and symmetric/copy separately with a three-second
benchmark interval and the Go test CPU and memory profile flags.

For the callback comparison, build with SCHEDTEST_STUDY_LANES=callbacks
in the first command above. Add SCHEDTEST_STUDY_COLD=1 for cold child
builds. The timing series used the same Go version, machine, CPU 12,
GOMAXPROCS=1 and 200 ms target as the worker rows. The last race tests
overlapped the start of sampling on other cores. From the lanes package
directory, use the following commands with the absolute output path.

```sh
bench=$(find "$out" -maxdepth 1 -type d -name 'bench-*')
for round in $(seq 1 20); do
  modes="plan fixed"
  if [ $((round % 2)) = 0 ]; then modes="fixed plan"; fi
  for mode in $modes; do
    GOMAXPROCS=1 GOMEMLIMIT=4GiB taskset -c 12 \
      "$bench/CallbackCollect.$mode.test" -test.run='^$' \
      -test.bench='^BenchmarkStudyCallbackCollect$' -test.benchmem \
      -test.benchtime=200ms >> "$bench/$mode.txt"
  done
done
benchstat "$bench/plan.txt" "$bench/fixed.txt"
```

For the channel comparison use the same machine and Go version.
Build both backends from 6c4186ad using the following command.

```sh
out=$(mktemp -d)
GOMAXPROCS=8 GOMEMLIMIT=4GiB SCHEDTEST_STUDY_LANES=channels \
  SCHEDTEST_STUDY_BUILD=1 SCHEDTEST_STUDY_BENCH="$out" \
  go test -count=1 -v -run '^TestCompiledBenchmarks$' .
```

From internal/ssac/testdata/lanes, run Receive.model.test,
Receive.fixed.test, Send.model.test and Send.fixed.test from the
output directory in that order, reversing it on alternate rounds
for 20 rounds. Pin each fresh process to CPU 12 with GOMAXPROCS=1
and GOMEMLIMIT=4GiB. Compare the model and fixed logs with benchstat.

```sh
-test.run='^$' -test.bench='^BenchmarkStudy(Receive|Send)$' -test.benchmem -test.benchtime=200ms
```

For separate CPU and memory profiles select one sub-benchmark per
process, such as `-test.bench='^BenchmarkStudySend$/^symmetric$'`,
with a five-second benchmark interval. Inspect cumulative CPU and
allocated bytes with go tool pprof.

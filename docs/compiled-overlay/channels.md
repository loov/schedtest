# Channel transfers in typed snapshots

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [saved schedules](../replay.md#saved-schedule-compatibility) before replaying a channel failure.

The [fixed emitter](../../internal/ssac/channel.go) now runs the
[three select examples](../../examples/selectcase/selectcase_sched_test.go)
with the model's scheduling choices. It agrees with both model modes
on every prefix of their 200 schedules. Their complete searches take
66–78% less time than the default model. The saved plans expose
[different schedules](groups.md#channel-scheduling-differences),
so this experiment leaves the generated performance target open.

[Symmetric workers](lanes.md#workers-waiting-on-channels) can now
share these channels. Their pending operations move with the workers
when the compiler forms a canonical key.

## What happens at a channel operation

The emitter resolves each channel to a setup allocation. A pending
operation names a table of cases in source order. The actor evaluates
all send operands before parking, including those for losing cases.
The [transfer code](../../internal/ssac/channel.tmpl) counts enabled
variants without allocating a list and repeats the enumeration up to
the chosen variant on resume.

* For each case, offer an immediate transfer first, then eligible
  partners in actor and case order. With an empty buffer a sender can
  enqueue or deliver directly. With a full buffer a receiver can
  take the oldest item or take it and refill from a waiting sender.
* A select with a default or an immediately ready case cannot be a
  parked partner. It can initiate a transfer. If no case is immediately
  ready, a default remains possible even when a peer could participate.
* Commit both sides together. Keep the peer's result in shared,
  journaled storage until its handoff runs. This preserves the rule
  that only the scheduled actor writes its private frame. Removing
  a buffered item shifts the remaining entries and clears the tail
  so equal queues have equal keys.
* A producer that commits its last send yields before closing. If
  the receiver committed the send, the producer resumes at a handoff
  and can close in that step. A dedicated closer can close on entry.
  A deferred close follows the same rule when the actor unwinds.
  If the last operation releases a mutex or every path to close
  has performed a scalar atomic operation, the actor yields before
  closing. The [reuse mutation](atomics.md#mutation-checks)
  exercises that gap after a load.
* A channel of `struct{}` keeps its count, capacity and closed bit.
  Its buffer has zero payload words. A receive still commits the
  transfer and supplies the comma-ok result.

## Causes and waits

For direct sends and receives on one setup channel, the generated
machine can [replay a failed path](../../fixed_history.go) to explain
each step. It tracks the preceding step of the same actor, handoffs,
the writer of the queue length and the writers of the occupied slots.
A dequeue shifts the contents, so it depends on every occupied slot.
A full-buffer handoff replaces the tail without changing the length.
These records live only during replay.

The [comparison](../../internal/ssac/testdata/fixed/queuehistory.txt)
walks every prefix for two sends and two receives at capacities zero,
one and two. It checks causes, wakeups and outstanding wait reasons.
Replaying the same events twice must preserve the causal edges
and record each wakeup only once. The typed machine names the resource `channel`. The model includes its
heap address. The proof excludes selects, closes, helper calls,
checks, other shared fields and private addressable memory. Unsupported
layouts leave the history callback unset.

## Initial buffers and disabled cases

Setup can [fill and close a channel](../../compiled_initial_channel_test.go)
before actors run. The constructor stores the initial messages in FIFO
order and preserves their values at each send. A send that would block
fails at its source line. When the case supplies the capacity, the
constructor checks each send against the capacity saved at make.

A [constant nil channel](../../compiled_nil_channel_test.go) in a select
keeps its case index. The actor evaluates a disabled send's value but
the offer skips that case when counting transfers. TestChannels matches
the model across 12 schedules including closed reads after draining.
The full buffer in TestBufferedHandoff matches across 25 schedules,
including a receive that refills the buffer from a waiting sender.

## Channel capacity from a case input

The [setup code](../../internal/ssac/channel.go) saves the capacity
when it evaluates `make`. Each search uses that value for readiness,
buffer transfers and `cap`. A capacity of zero requires a rendezvous.
For a size supplied by a case input, every integer or boolean channel
reserves 64 payload words per snapshot even if the input requests a
smaller buffer. A constant size reserves only the requested slots.

The [case tests](../../compiled_case_channel_test.go) reuse each compiled
factory at capacities 0, 1, 2 and 64. Pipe sends two messages. Drain
adds a deferred close. The overlay matches the model on the passing
and failing variants at every capacity.

| Case | Capacity 0 | Capacity 1 | Capacity 2 | Capacity 64 |
| --- | ---: | ---: | ---: | ---: |
| Pipe, complete schedules | 8 | 18 | 16 | 16 |
| Drain, complete schedules | 6 | 11 | 11 | 11 |

The [replay](../../internal/ssac/testdata/fixed/casechannel.txt) for
TestChannelWaitHistory follows a five-step failure. After the third
step the second sender is blocked at capacity one and ready at two.
The test checks the pending operation and the panic. Recording the
channel history for diagnostics remains open.

## Agreement and replay

The [test harness](../../compiled_channel_test.go) builds twice per
scenario. The first build disables the old runners and checks default
search, compact search with audit, exhaustive search and all three
reductions with Verify. The second runs a [lockstep walk](../../internal/ssac/testdata/fixed/graph.txt)
against the default model and Interpret separately. Each walk checks
enabled actors, labels, variants, invariant success and terminal status.
A map in each direction checks that two prefixes merge in one machine
exactly when they merge in the other. The test compares observable
behavior and state equivalence. It does not compare the underlying heaps.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Stream | 22 | 34 | 13 | 122 |
| JobResult | 18 | 32 | 16 | 39 |
| QueuedResult | 20 | 33 | 16 | 39 |
| Pair | 9 | 12 | 5 | 8 |
| Poll | 22 | 35 | 16 | 28 |
| Closed | 4 | 5 | 2 | 2 |
| Drain | 20 | 32 | 13 | 39 |
| Deliver | 9 | 12 | 4 | 6 |
| Signals | 18 | 28 | 11 | 32 |
| Relay | 23 | 44 | 22 | 152 |
| DeferredOnly | 4 | 5 | 2 | 2 |
| DeferredHelper | 12 | 18 | 7 | 11 |
| TestDeferredClose | 9 | 12 | 4 | 6 |
| fusedDeferredClose | 16 | 24 | 9 | 16 |
| AtomicClose | 18 | 26 | 9 | 16 |

The [deferred close tests](../../compiled_deferred_close_test.go)
check 51 schedules across the last five rows. A separate panic test
checks the order of unwinding and replay in both directions. The
compiler resolves the channel when registering the defer and checks
the order of operations after expanding the deferred calls.

The [extra cases](../../internal/ssac/testdata/selectcase) exercise
signed and wide integers, mixed sends and receives, duplicate send
arms, default selection, comma-ok results and buffered values after
close. Stuck fills a buffer and blocks on a second send. Replaying
the failure preserves the first value and the blocked actor.

[Snapshot](../../internal/ssac/testdata/selectcase/replay.go) parks a
sender with two cases, then overwrites the input from the receiving
actor. The second case still delivers 1 when the input has become 5.
The invariant fails for either initiator. The [replay check](../../internal/ssac/testdata/fixed/channelreplay.txt)
passes each runner's failure to the other and compares the complete
choices, including labels and variants. It covers the default model,
Interpret and ModelCompare. The adjacent passing schedules check
the first case and reversed entry order.

## Search cost

Median µs per complete search after setup and compilation. All four
modes agreed on states, steps and paths. Regions use the existing
hybrid overlay. Whole uses compiled operations with general storage.
Fixed emits a typed world for the scenario.

| Scenario | Model | Regions | Whole | Fixed | Model → fixed bytes | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Stream | 25.63 | 25.53 | 34.41 | 5.94 | 25,460 → 10,156 | 238 → 24 |
| JobResult | 23.21 | 23.53 | 30.21 | 7.84 | 22,004 → 10,140 | 219 → 41 |
| QueuedResult | 27.73 | 28.92 | 40.88 | 6.23 | 41,492 → 11,756 | 357 → 23 |

Building each fixed binary took 277–346 ms with a warm cache. These
small searches alone would need many repetitions to cover that cost.
The experiment does not address distribution or startup.

In separate three-second profiles, recording visited states in
traversal.claim accounted for 38–44% of cumulative CPU samples and
61–72% of allocated bytes. Transfer enumeration accounted for 3–6%
of cumulative CPU samples. Compiler escape analysis with -m=2 reported
that the world pointer stays local to the call for channel offers,
enumeration, transfer and apply in all three binaries.

### Smaller pending operations

The initial representation reserved a value for every case. Only
sends need saved operands. A completed receive can reuse slot zero.
The channel capacity bound also allows a 32-bit queue length.
A separate experiment alternated the two fixed binaries for 20 rounds.

| Scenario | Snapshot bytes | Search µs | Bytes per search | Allocations |
| --- | ---: | ---: | ---: | ---: |
| Stream | 112 → 96 | 5.80 → 5.56 | 11,180 → 10,156 | 24 → 24 |
| JobResult | 328 → 288 | 9.94 → 7.35 | 11,420 → 10,140 | 41 → 41 |
| QueuedResult | 160 → 120 | 7.88 → 5.67 | 7,772 → 11,756 | 43 → 23 |

QueuedResult crossed Go's 128-byte inline map key limit. The visited
map stopped allocating one key per state but reserved more bytes in
its tables. The smaller representation used 51% more bytes per search
there. Keep it for the 28% time reduction and measure map growth on
larger workloads before choosing a general storage policy.

## Limits

The emitter accepts bounded channels of basic integers, booleans and
`struct{}`. Each `make` reserves one queue. Captured variables can
share it through a single assignment during setup. [Aliases](../../compiled_channel_test.go)
can be send-only or receive-only. Repeated setup helper calls with
fresh channels keep distinct queues. A closure can capture a channel
before its setup assignment. [Recursive helpers](calls.md) can receive
through a directional parameter bound to that channel.
One straight-line producer can perform all sends and then close the
channel. On a channel with no sends, a single actor can also close
while holding a plain mutex, after releasing it, or after a scalar
atomic operation or notification. A competing try-lock can make both
acquisition and release visible. These rules apply to direct and
deferred closes. Other senders, dynamic identity, pointer payloads,
empty selects and repeated transfers in loops remain unsupported.
The dispatch check proves
the blocking select's final panic unreachable by following every
index comparison. A reachable [scalar panic](control.md#panic-replay)
in a case body now reports a typed fault.

Channel machines declare unknown access because a transfer can change
another actor's offer without changing a buffer. Verify exercises
the reductions conservatively. This gives no evidence for pruning
independent channels.

With `SharedMemory`, loading a captured channel variable introduces
a read. The [deferred close tests](../../compiled_deferred_close_test.go)
match the model over ten schedules with a single close, 53 with a
generic producer and 47 with an atomic store before close. A read
following a completed handoff can require a new pause before close.

The [callback fixtures](../../internal/ssac/testdata/selectcase/shared.go)
read a channel length, poll a channel or attempt an atomic compare
and swap before closing a different channel. The compiler preserves
each captured channel read. A nonblocking receive can take the
default arm and pause before close, or receive from an empty closed
channel and continue immediately. The [graph tests](../../compiled_litmus_test.go)
compare all 60 schedules where both arms lead to close.
The [case input tests](../../internal/ssac/testdata/caseinput/channel_test.go)
exercise a rendezvous and buffered sends in the compiled child.
General channel histories and panic handling remain open. Measuring parity for channels
still requires a plan with equivalent scheduling. With support for
[actor assertions](mutexes.md#actor-assertions), the fixed emitter
also runs all six schedules of the [delivery example](../../examples/channel/channel_test.go).

## Reproduction

The [360 samples](channel-samples.csv) cover 20 rounds per workload
and mode on linux/amd64, Go 1.27.5, AMD Ryzen 9 9950X3D2. The channels
series used 947afe74. The operands series compares 048eae5c with the
layout in d5bc5ee7. Each invocation ran a fresh process with a warmup
and a 100 ms benchmark target. The order reversed on alternate rounds
for the four-mode series. The layout experiment reversed the order
of the two modes and kept workload order fixed. Other tests ran on
separate cores. Compare within each series.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
tests='^TestFixed(Channel.*|CaseChannel|DeferredClose|AtomicClose)$'
go test -count=1 -run "$tests|^TestCompiledChannelSchedules$" .
GOFLAGS=-race go test -count=1 -run "$tests" .
CGO_ENABLED=0 GOARCH=386 go test -count=1 -run "$tests" .
out=$(mktemp -d)
SCHEDTEST_STUDY_CHANNELS=1 SCHEDTEST_STUDY_BENCH="$out" \
  taskset -c 0-7 go test -count=1 -v -run '^TestCompiledBenchmarks$' .
benchstat "$out"/bench-*/{model,region,whole,fixed}.txt
```

For the layout comparison set SCHEDTEST_STUDY_FIXED=1 and
SCHEDTEST_STUDY_BUILD=1 in the benchmark command at both revisions.
Run each saved NAME.fixed.test binary with -test.run=^$,
-test.bench=^BenchmarkStudy, -test.benchmem and -test.benchtime=100ms.

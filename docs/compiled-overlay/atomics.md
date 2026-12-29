# Scalar atomics in typed snapshots

> [Historical compiler study](../compiled-overlay.md#research-archive).
> For the modeled atomic operations available today, see the [Go subset](../model.md#scope).

The [SSA emitter](../../internal/ssac/atomic.go) stores one scalar per
captured atomic. For example, a store evaluates its argument, saves
it in the actor frame if needed, then parks. The write happens when
the scheduler resumes that actor. Changing the source of the argument
while the actor waits cannot change the pending store. A load reads
the shared slot on resume.

## Supported operations

Direct methods on Bool, Int32, Int64, Uint32 and Uint64 in sync/atomic
can use a captured variable or a field of a shared record. The integer
package functions can use a captured scalar address. The compiler
resolves the operation by its declaration and the address by its
world slot. The journal and reduction masks use that same slot.

Actors can load, store, swap, compare and swap, add, and apply bitwise
And or Or where the type supports the operation. Addition returns the
new value. Swap, And and Or return the old value. The compiler counts
a compare and swap as a potential write even when it fails. Setup
can load and store directly. Invariants can load without suspending.

[Deferred stores](../../internal/ssac/defer.go) share a stack with
mutex releases and [WaitGroup completions](waitgroups.md) at compile
time. At an actor's final return the compiler can [split the exit](mutexes.md)
for each distinct stack. [ConditionalStores](../../internal/ssac/testdata/atomics/conditional.go)
has three stacks and two common pauses. Earlier joins still require
the same pending calls. The compiler expands them in reverse order before
computing which registers to save across each pause. A helper return
pops its own calls. A scalar panic unwinds all pending calls.

The experiment rejects dynamic targets, defer stacks that change
across a loop, other deferred atomic operations, Pointer, Value and
Uintptr. Snapshot validation excludes uintptr.

## Agreement

The [tests](../../compiled_atomic_test.go) compare these successful
searches with the default model and Interpret. They check offers and
state merges in both directions at every prefix. With the old runners
disabled they check ordinary and exhaustive searches, compact rollback
with Audit, and partial order, dynamic order and DPOR with Verify.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Compete | 31 | 48 | 19 | 58 |
| Words | 14 | 14 | 1 | 1 |
| Argument | 7 | 8 | 3 | 3 |
| Repeated | 7 | 7 | 1 | 1 |
| Deferred | 28 | 42 | 15 | 44 |
| ConditionalDefer | 6 | 6 | 2 | 2 |
| ConditionalStores | 71 | 132 | 62 | 344 |
| TestAtomic | 28 | 44 | 17 | 45 |
| TestOperandOrderActors, atomic | 12 | 18 | 7 | 10 |
| fusedSend | 17 | 25 | 9 | 18 |

The [first five fixtures](../../internal/ssac/testdata/atomics/program.go)
also run with SharedMemory and each model reduction under Verify.
The [panic check](../../internal/ssac/testdata/fixed/atomicpanic.txt)
compares both pauses during unwinding and checks the value after each
store. The [projection check](../../internal/ssac/testdata/fixed/atomicprojection.txt)
replays the failing variant of TestNativeProjection in both machines.

## Mutation checks

All five [mutation setups](../../internal/modeltest/mutation_test.go)
compile for both inputs. The [comparison](../../internal/ssac/testdata/fixed/publication.txt)
walks every prefix with the default model, Interpret and ModelCompare.
For a faulty input, each machine replays both the original schedule
and the reproducer from the other machine. The tests check the blocked
actor for a deadlock and the source and type for a panic. SharedMemory
adds ordinary reads of the case parameter, so the test checks outcomes
and replay on that model's own schedules.

| Setup | Fault | Control schedules | Example failing schedule |
| --- | --- | ---: | --- |
| notification | Set ready without waking the waiter | 7 | `0,0,1,1` |
| readCursor | Report an empty queue after refreshing the cursor | 1 | `0,0,0` |
| publish | Set ready before storing the payload | 10 | `0,0,1,1,1` |
| reuse | Overwrite the buffer before receiving the close | 4 | `0,0,1,1` |
| increment | Return after a failed compare-and-swap | 164 | `0,0,1,1,0,1,2,2,2` |

The schedules above come from default model searches on linux/amd64.
In increment, both workers load the old value before either attempts
the swap. Minimization can reverse which worker wins. The waiter
still sees one increment after both workers call Done.

The [condition wait](mutexes.md#condition-variables) in notification
can only deadlock if the waiter parks before the writer sets ready.
The [record result](calls.md#returning-a-record) in readCursor fails
even with a single actor. The same [test table](boundary.md#building-and-binding)
also runs inside one compiled test process.

## Matching schedgen

The [reference plan](../../internal/ssac/testdata/atomics/plans.go)
uses an explicit registration step. Both actors load the counter
and try to increment it with a compare and swap. A successful writer
sets the flag. The [comparison](../../internal/ssac/testdata/fixed/atomicplan.txt)
matches choices by actor and variant because the plan names gates by
field and the SSA machine names them by atomic operation. It checks
both shared values, the invariant and a one-to-one mapping between
state keys across all 48 transitions.

## Search and build cost

Both searches meet the [timing target](../compiled-overlay.md#5-retire-both-backends)
for this counter. The result covers 31 visited states and 19 paths
with symmetry disabled. Both actors run the same code and share a frame
layout. Larger frames and different contention patterns need separate
measurements.

| Storage | Plan µs | SSA µs | Paired median SSA/plan | Upper 95% | Bytes plan → SSA | Allocations plan → SSA |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Copy | 5.766 | 5.400 | 0.9358 | 0.9370 | 9,516 → 9,516 | 25 → 25 |
| Compact | 5.794 | 5.338 | 0.9230 | 0.9248 | 8,088 → 8,064 | 62 → 61 |

Benchstat measured 6.34% less time for copy and 7.86% less for
compact (20 samples per runner, both p < 0.001). The paired columns
use the [mutex study bootstrap](mutexes.md#reproduction). Each search
starts from an already prepared machine.

The [build harness](../../compiled_bench_test.go) timed one child
build per runner with a warm Go cache and one with a fresh cache
per binary. These observations exclude loading SSA, generating the
plan and emitting Go. The first process includes startup and one
compact search with Audit.

| Runner | Warm build | Cold build | First process after cold build |
| --- | ---: | ---: | ---: |
| Plan | 192 ms | 5.53 s | 1.62 ms |
| SSA | 192 ms | 5.55 s | 1.65 ms |

## Reproduction

The [80 samples](atomic-samples.csv) come from 88f045dd on linux/amd64,
Go 1.27.5, AMD Ryzen 9 9950X3D2. Run the tests and build both binaries
from the repository root.

```sh
export GOMAXPROCS=8 GOMEMLIMIT=4GiB
go test -count=1 -run '^TestFixedAtomic.*$' .
export SCHEDTEST_STUDY_ATOMICS=1 SCHEDTEST_STUDY_FIXED=1 SCHEDTEST_STUDY_BUILD=1
out=$(mktemp -d)
mkdir "$out/warm" "$out/cold"
SCHEDTEST_STUDY_BENCH="$out/warm" taskset -c 8-15 go test -count=1 -v -run '^TestCompiledBenchmarks$' .
SCHEDTEST_STUDY_BENCH="$out/cold" SCHEDTEST_STUDY_COLD=1 taskset -c 8-15 go test -count=1 -v -run '^TestCompiledBenchmarks$' .
```

Run the warm binaries in fresh processes, reversing the order on
alternate rounds. Each invocation measures copy and compact.

```sh
cd internal/ssac/testdata/atomics
export GOMAXPROCS=1
for i in $(seq 1 20); do
    order="plan fixed"
    if [ $((i%2)) = 0 ]; then order="fixed plan"; fi
    for runner in $order; do
        taskset -c 12 "$out"/warm/bench-*/Compete."$runner".test \
            -test.run='^$' -test.bench='^BenchmarkStudyCompete$' \
            -test.benchmem -test.benchtime=200ms >> "$out/$runner.txt"
    done
done
benchstat plan="$out/plan.txt" ssa="$out/fixed.txt"
```

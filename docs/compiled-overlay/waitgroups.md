# Wait groups in typed snapshots

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [scheduling points](../model.md#what-runs) for the current model.

The [compiler](../../internal/ssac/waitgroup.go) represents a setup
WaitGroup as one signed 32-bit counter. Each Wait parks even if the
counter is already zero. The scheduler offers the continuation only
when the counter is zero. Done decrements the counter in the current
step. The access mask for that step includes both a read and a write.
The continuation of Wait reads the same slot.

## Limits

Setup can add a constant nonnegative amount more than once, provided
the total fits in int32. The compiler charges each Done site against
that total once per possible actor. It counts a deferred Done when the
actor registers it, before copying it to each return and panic exit.
This rules out a negative counter but can reject safe programs with
mutually exclusive calls. A missing Done can still produce a deadlock.

The receiver can be an alias, a field of a captured record or an address
passed to a helper. The compiler needs one known slot at every use.
It rejects actor-side Add, repeated Done in a loop, deferred Wait,
dynamic receivers and WaitGroup.Go. The experiment covers the default
model without contracts that observe the counter.

## Agreement

The [graph tests](../../compiled_waitgroup_test.go) compare every
prefix, including merges in both directions, with the default model
and Interpret. The compiled searches also run with the old runners
disabled, compact storage under Audit and each supported reduction
under Verify.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Join | 20 | 40 | 21 | 60 |
| Order | 7 | 9 | 3 | 3 |
| Zero | 3 | 3 | 1 | 1 |
| Retry | 37 | 72 | 36 | 164 |
| TestDependencies, wait | 4 | 5 | 2 | 2 |
| lostUpdate | 8 | 13 | 6 | 6 |

The [first four setups](../../internal/ssac/testdata/waitgroup/program.go)
also run with SharedMemory and each model reduction under Verify.
Join waits from two actors and uses a generic helper to finish one
worker. Order checks that a deferred atomic store runs before the
worker releases the waiter. Retry calls a helper that can lose a
compare-and-swap and try again. A [blocked waiter](../../internal/ssac/testdata/fixed/waitgroup.txt)
checks the deadlock cause and the terminal state after replay.

Three [model test setups](../../internal/ssac/testdata/fixed/waitcounts.txt)
also deadlock with the default configuration. TestWaitReason leaves
the counter at two. The direct and deferred calls in TestReplacedOperation
each leave it at one. Those tests check the compiled counter, access
mask and deadlock. The [wait graph](../../fixed_history.go) replays the
path and reads the counter at each actor's final Wait gate. This counts
later Done calls, including deferred ones. Ready waiters have no edge.
The [grouped fixture](../../internal/ssac/testdata/fixed/waitgroups.txt)
checks two counters and multiple waiters. The original TestWaitReason
passes in the guarded package. Replacing Done remains unsupported.

The [lostUpdate setup](../../internal/modeltest/memory_test.go) uses
ordinary increments. The default model runs each increment in one
step. SharedMemory can interrupt the increment between its read and
write and expose a lost update. The fixed compiler does not yet
instrument those accesses.

The [Run fixture](../../internal/ssac/testdata/boundary/waitgroup_test.go)
checks all 30 schedules for two workers sending signals before their
deferred Done calls. The waiter must see both buffered signals.

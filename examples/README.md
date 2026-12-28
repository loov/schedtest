# Examples

## Start with one test file

From the repository root, run any of these with Go 1.26 or later.
Each example fits in one file. Counter and Channel build a compiled
child automatically with [RunTest](../docs/compiled-overlay/boundary.md).
The [first test guide](../docs/first-test.md) walks through the same
counter using the interpreter.

| Read | What to look for | Run |
| --- | --- | --- |
| [Counter](basic/counter_test.go) | Two callers share a counter. An invariant checks that each call counts once. | `go test -v ./examples/basic` |
| [Channel](channel/channel_test.go) | A consumer checks the value and the close, even if it runs first. | `go test -v ./examples/channel` |
| [Queue](queue/queue_test.go) | Two callers push or pop. A sequential model checks the results. | `go test -v ./examples/queue` |

Try removing `close(jobs)` from the channel example. The second receive
will block. Run the test again to see how schedtest reports a deadlock.

## Find a bug on purpose

[Dining philosophers](philosophers/README.md) shows how a test can
check for a specific failure. Trace a deadlock through five mutexes,
try two fixes, then find a cycle that leaves one philosopher hungry
while everyone else eats.

## Declare the lock order

[Lock order](lockorder/README.md) states in a comment which lock comes
first. A single transfer that takes its locks the wrong way fails the
test, without the second actor and the schedule that would deadlock.

## Run a compiled scenario

[Selectcase](selectcase/selectcase_test.go) uses the experimental
[`RunTest` boundary](../docs/compiled-overlay/boundary.md). Run
`go test ./examples/selectcase` to explore a waiter taking a job result
or cancellation. The test compiles the package in a temporary directory.
The [scenarios](selectcase/selectcase_sched_test.go) need no generation
directives or checked-in plan.

## Explore compiled schedules

Run these examples with `go test`. The first selected test or benchmark
builds the compiled child. The package keeps its scenarios in ordinary
Go files. See [how to use RunTest and RunBenchmark](../docs/compiled-overlay/boundary.md).

| Example | What it shows |
| --- | --- |
| [race](race/race_sched_test.go) | Request handlers losing page hits and replaying the failure |
| [counter](counter/counter_sched_test.go) | Comparing native and compiled stock counts across an inspection |
| [ledger](ledger/ledger_sched_test.go) | An account selected by index, a deferred audit and a receipt issued after a pause |
| [barrier](barrier/pool_sched_test.go) | A worker pool and a reporter, using a wait group, a reader-writer lock, Once and atomics |
| [mailbox](mailbox/mailbox_sched_test.go) | A one-shot job result with waiters, a missing Set and retried Sets on a timer |
| [signal](signal/signal_sched_test.go) | A result handed to one waiter with Cond.Signal, which may run before anyone waits |
| [indexed](indexed/indexed_sched_test.go) | A latency histogram with 4,097 buckets, measuring the cost of small writes to a large state |
| [rowbuffer](rowbuffer/) | A bounded buffer with cancellation and timeout races, checked against native Go |

Race, counter and indexed are test-only models with no
production code. Ledger, barrier, mailbox, signal and rowbuffer test an ordinary
implementation that works without schedtest. The [row buffer
README](rowbuffer/README.md) walks through its scenarios.

Run `go test ./examples/...` from the repository root.

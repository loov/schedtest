# Examples

The examples run from the simplest to the most involved. Each package
has a `schedtest_gen_test.go` with private helpers that `go generate`
writes from the package's [generated runner](../docs/schedgen.md)
directives.

| Example | What it shows |
| --- | --- |
| [race](race/race_sched_test.go) | Request handlers losing page hits, explored by all three runners |
| [counter](counter/counter_sched_test.go) | Warehouse returns keeping a local stock count across an inspection, and a machine built by hand |
| [ledger](ledger/ledger_sched_test.go) | An existing method called as one atomic step |
| [barrier](barrier/pool_sched_test.go) | A worker pool and a reporter, using a wait group, a reader-writer lock, Once and atomics |
| [mailbox](mailbox/mailbox_sched_test.go) | A one-shot job result with waiters, a missing Set and retried Sets on a timer |
| [selectcase](selectcase/selectcase_sched_test.go) | A waiter taking a job result or a cancellation with select, including FIFO waiters |
| [indexed](indexed/indexed_sched_test.go) | A latency histogram with 4,097 buckets, measuring the cost of small writes to a large state |
| [rowbuffer](rowbuffer/) | A bounded buffer with cancellation and timeouts on the generated runner and its native replay |

Race, counter, selectcase and indexed are test-only models with no
production code. Ledger, barrier, mailbox and rowbuffer test an ordinary
implementation that works without schedtest. The [row buffer
README](rowbuffer/README.md) walks through its scenarios.

Run `go test ./examples/...` from the repository root.

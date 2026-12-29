# A bounded row buffer

Two writers fill separate columns in a ring with two slots. Two readers
share a cursor. The third row must reuse the first slot without overwriting
unread data.

The [buffer](buffer.go) uses ordinary Go mutexes and condition variables.
The [native test](buffer_test.go) runs the original methods. The
[scheduling tests](buffer_sched_test.go) call the same methods in two
compiled scenarios and compare copied and reversible searches.

- `Transfer` must produce all three rows in order.
- `Interruptible` can also stop after zero, one or two rows. The first
  cancellation or timeout to acquire the lock wins. It must wake both
  readers and writers and prevent further reads and writes.

Run these commands from the repository root.

```sh
go test ./examples/rowbuffer -v
go test ./examples/rowbuffer -run '^$' -bench BenchmarkInterruptible -benchmem
```

In `TestDeadlineRace`, writer 0 fills the ring while writer 1 has yet to
start. Readers 2 and 3 need the missing column. Actor 5 sleeps for 1 ms
on the model clock and wakes at the lock. At that point actor 4
can still acquire the lock first and cancel the transfer. The test replays
both orders and checks that every waiter can exit.

Swapping writers or readers preserves these checks. The symmetry test
compares the set of outcomes with the full search before relying on
that reduction.

[The storage test](transfer_test.go) uses the same actors without the
invariant or terminal predicate. It saves and restores a checkpoint
every 500 paths and checks that the resumed search visits the same
1,387 states and takes the same 4,332 steps as a single search.

To include machine construction and the first search in each timed
iteration, run the following benchmarks. Both warm up package loading.
`BenchmarkTransferFirst` includes compact search. `BenchmarkTransferManaged`
sets an instruction limit to force managed frames. Both use the public
state IDs for storage and checkpoint cases.

```sh
go test ./examples/rowbuffer -run '^$' -bench '^BenchmarkTransfer' -benchmem
```

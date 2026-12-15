# A bounded row buffer

Two writers fill separate columns in a ring with two slots. Two readers
share a cursor. The third row must reuse the first slot without overwriting
unread data.

The [actors](actors.go) use ordinary Go mutexes and condition variables.
The [tests](actors_test.go) run the original methods and compare three
ways to explore the generated plans.

- `Transfer` must produce all three rows in order.
- `Interruptible` can also stop after zero, one or two rows. The first
  cancellation or timeout to acquire the lock wins. It must wake both
  readers and writers and prevent further reads and writes.

Run these commands from the repository root.

```sh
go test ./examples/rowbuffer -v
go test ./examples/rowbuffer -run '^$' -bench BenchmarkTransfer -benchmem
```

In `TestDeadlineRace`, writer 0 fills the ring while writer 1 has yet to
start. Readers 2 and 3 need the missing column. The clock advances by
1 ms, then actor 5 starts the timeout callback. At that point actor 4
can still acquire the lock first and cancel the transfer. The test replays
both orders and checks that every waiter can exit.

Swapping writers or readers preserves these checks. The symmetry test
compares the set of outcomes with the full search before relying on
that reduction.

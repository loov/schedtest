# Generate a plan

A goroutine search replays earlier steps to reach each branch. A generated
plan can copy the shared data and each actor's local variables instead.
You can still run the original functions to compare results.

## Compile a scenario

Move the body of the [counter test](../README.md) into a named function
in `actors.go`. Mark the function with `//schedtest:scenario`.

```go
package counter

import "github.com/loov/schedtest"

//go:generate go run github.com/loov/schedtest/cmd/schedgen -in actors.go -out frames.go

//schedtest:scenario
func Counter(s *schedtest.Scenario) {
	var count, writes int
	s.Group("increment", 2, func(a *schedtest.Actor) {
		a.Step("read")
		old := count
		a.Step("write")
		count = old + 1
		writes++
	})
	s.Invariant(func() bool { return count == writes })
}
```

Run `go generate`. Choose one of these calls in the test.

| Call | What runs |
| --- | --- |
| `schedtest.Test(t, Counter)` | The original actors as goroutines |
| `schedtest.Test(t, NewCounter())` | Copies of the generated state |
| `schedtest.Test(t, NewCounter(), schedtest.Replay)` | Generated actors as goroutines |

All three should find the lost update. For a passing test, move the read
and write into one step. See [the four-writer tests](../examples/race/actors_test.go)
for comparisons between the two engines.

Use `-in .` when declarations span files. Package mode asks `go list`
for active Go files, skips tests and the output file, and requires pure
Go. Keep the output in the same package. To check support without writing
files, run `go run github.com/loov/schedtest/cmd/schedgen -in . -explain`.

### What the compiler can capture

- Declare shared variables before registering actors. Start with zero
  values of type `int`, `bool`, `string` or fixed arrays of those types.
- Use inline functions with `Go` or `Group`, or put one `Go` inside
  `for range N`. Names and group sizes must be constants.
- Start each actor with `Step`, an assignment from `Choose` or a supported
  communication operation. Use literal labels and positive literal choice
  counts. Each predicate must contain a single return expression.
- For a bounded slice, use `items := make([]int, 0, 4)` in setup. The
  model supports indexing, `len`, `cap` and `items = append(items, value)`.
  Exceeding capacity fails the model.

### Channels and select

The [delivery example](../examples/selectcase/actors.go) races a send
against cancellation. Each ready case is a separate choice. A default
case runs only when no communication is ready. Use scalar elements,
literal or local send values and single-value receives. The compiler
supports `close`, including a timer callback that closes a cancellation
channel.

By default, channels need a positive constant capacity. Blocked actors
compete again when the buffer becomes ready. For FIFO waiters, add
`//schedtest:queued` immediately above `//schedtest:scenario`. Parking
and resuming then take separate steps. A sender can deliver directly
to a waiter. Selecting one case removes its actor from the other queues.

Queued scenarios also support unbuffered channels and `len(ch)`. Use a
different channel for each select case. Queued scenarios cannot use
symmetry reduction. See `Handoff` and `Pipeline` in the delivery example.

## Compile individual actors

Mark a function with `//schedtest:actor`. Give it a `*schedtest.Actor`
and a pointer to a named state struct. A method on that struct may take
zero arguments or one `*schedtest.Actor`. Begin with a scheduling point
or lock acquisition. See [Increment](../examples/counter/actors.go).

Static helpers with matching arguments and no results can suspend.
The generated frame holds a program counter and the locals needed after
the next scheduling point, including those in the caller. Locals may be
integers, strings, booleans or named versions of these types. Shared
fields can also contain nested structs and arrays.

A pointer such as `entry := &w.Accounts[i]` stores the index into the
fixed array. Use it only to dereference the element or select a field.
Avoid pointers to locals, arbitrary heap aliases and recursion.

Mark a method with `//schedtest:atomic` to run it inside one step. The
method can take arguments, use defers and early returns, and return
multiple scalar results to locals. It must terminate, use only modeled
state and perform no hidden synchronization or I/O. The compiler assumes
it may change any shared field. See [ledger](../examples/ledger/actors.go).

### Combine actors

Add a separate directive to build a plan from named actors.

```go
//schedtest:scenario Contended Receive*2 Send*2
//schedtest:scenario Timed Receive Send@1ms Send@2ms
```

These [mailbox plans](../examples/mailbox/actors.go) generate
`NewContended()` and `NewTimed()`. The duration suffix starts one actor
after a positive delay. The deadline and callback are separate choices.
Generated timers support neither cancellation nor reset.

- A `sync.Mutex` becomes a controlled lock. An actor can defer an unlock
  immediately after its initial lock. All `sync.Cond` fields must share
  the world's single mutex. A notified waiter competes to reacquire it.
  Synchronized plans support up to 64 actors.
- The [barrier example](../examples/barrier/actors.go) uses a writer-preferring
  `sync.RWMutex`, one generation of a `sync.WaitGroup`, a nonblocking
  inline `Once.Do` callback and typed atomics. Set the wait group count
  in `plan.Initial`. Use separate statements for atomic operations on
  Bool, Int32, Int64, Uint32 and Uint64.

Both engines use `plan.Initial` and `plan.Check`. Start synchronized
replay with fresh frames, unlocked mutexes, empty waiter sets and pending
timers. Include the history used by checks in the state.

The [counter test](../examples/counter/actors_test.go) also shows how to
build a `Machine` by hand. `Offer` reports a label and variant count.
`Resume` applies a choice and stops at the next scheduling point. The
zero frame starts at the first step. A completed frame has PC `-1`.
Replacing these functions changes only the value search. Clear or rebuild
`Mutation`, `Access`, `Canonical` and `Representative` before using reductions.

For a larger example, follow the [row buffer](../examples/rowbuffer/).
Its two writers fill separate columns. The readers can reuse a slot only
after consuming a complete row. Cancellation and a timeout can race for
the lock while both readers and a writer wait.

## State encoders

To use generated frames with `Run.Go`, allocate one per actor.

```go
r.Go(func(a *schedtest.Actor) {
	new(IncrementFrame).Run(a, &world)
})
```

The frame tracks private locals. Set `r.State` for the shared data.
Mark a struct with `//schedtest:state` or name an existing type on the
command line.

```sh
go install github.com/loov/schedtest/cmd/schedgen
schedgen -in queue.go -out queue_state_test.go -state Queue -omit 'mu,items[].wake'
schedgen -in . -tests -out state_test.go -state Queue,reader,writer -omit Queue.mu
```

Assign `r.State = queue.EncodeState` or call `queue.EncodeState(s)` in
your callback. The encoder visits nested structs, arrays, slices,
integers, strings and booleans. It records a slice's nilness, length and
capacity. Regenerate after changing the input. See [what to include in a
snapshot](goroutines.md#decide-when-paths-can-merge).

Use `-tests` for same-package test files and a `_test.go` output. Qualify
omitted fields by type when generating several encoders together.

### Wrap a native method

```sh
schedgen -in . -native Queue -explain
schedgen -in . -out queue_sched_test.go -native Queue -state Queue -omit mu
```

For an exported pointer method `q.Pop()` that starts with `q.mu.Lock()`,
the wrapper `q.ScheduledPop(a)` offers a step before calling the original
method. Go still controls synchronization inside the call. Supply
`Run.Stop` to release blocked calls. Leave pruning off if you cannot
observe waiter state or caller locals.

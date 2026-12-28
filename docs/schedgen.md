# Generate a plan

The native runner replays earlier steps to reach each branch. The
generated runner runs code that `schedgen` writes from your scenario.
This code, a plan, copies the shared data and each actor's local
variables at each branch instead. You can still run the original
functions to compare results.

## Test existing methods

Leave the implementation alone. In a same-package file such as
`buffer_sched_test.go`, name the methods and check the resulting state.

<!-- doccheck: skip -->
```go
package rowbuffer

import (
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run github.com/loov/schedtest/cmd/schedgen
//schedtest:scenario Transfer Buffer.Write*2 Buffer.Read*2

func TestTransfer(t *testing.T) {
	plan := newTransfer()
	plan.Check = func(s transferState) error {
		if s.World.next > rows {
			return schedtest.Violation("read past the last row")
		}
		return nil
	}
	plan.Test(t, schedtest.Options{})
}
```

This starts two writers and two readers on one [Buffer](../examples/rowbuffer/buffer.go).
Use methods declared directly on the same local type with pointer
receivers. Each takes no arguments and returns no values.
The compiler follows calls into supported helpers. It reports unsupported
operations at their source locations. See the
[saved plan test](../internal/ssac/testdata/baseline/rowbuffer_checks.txt) for checks on the contents of the ring.

Run the test from the package directory without saving generated code.

```sh
go run github.com/loov/schedtest/cmd/schedtest explore -run '^TestTransfer$' .
```

For plain `go test` and editor support, run `go generate` and keep
`schedtest_gen_test.go` alongside the test. Regenerate after changing a
method or scenario. The helpers are private to the test package.

A saved plan does not notice that its source has changed. Until you
regenerate it, `go test` searches the code as it was, and can pass while
the current method has a bug. `schedtest explore` generates a new plan on
each run, unless you keep the plans under another name with `-out`. Then it
runs the saved plans and prints a warning if they are out of date. It
prints the same warning for encoders and native wrappers.

For `go test` in CI, first compare the file with the source. Run this in
the package directory, with the `-out` of your `go:generate` line if it
has one.

```sh
go run github.com/loov/schedtest/cmd/schedgen -check
```

The second line of the file records the flags that it was made with, unless
they are the defaults, so `-check` does not need them. If you do pass any,
it checks against those instead. A file from an earlier version has no such
line. Pass its flags, or regenerate it.

It writes nothing. If the file is missing or out of date, it names the file
and exits with status 1.

`schedgen` defaults to `-in . -tests -out schedtest_gen_test.go`. It reads
the active Go files and same-package tests selected by `go list`, excluding
the output. Set build flags through the environment, for example
`GOFLAGS=-tags=integration`. An `-overlay` there also replaces the source
that `schedgen` reads. Package mode requires pure Go. An unknown
`//schedtest:` name, or a directive in a place where nothing reads it, is
an error. Use `-tests=false` to exclude tests from the input.

Generated plans do not check [contracts](contracts.md), and `schedgen` does
not type-check their expressions, so it does not notice a misspelled name in
one. The interpreter does both. Run it on a scenario of the package as well.

The output repeats the build constraint of the files that hold the
directives, from their `//go:build` or `// +build` lines and names such
as `queue_linux_test.go`. These files must share one constraint. The
output also needs the constraints of every file it takes code from, such
as the methods, helpers, types and constants that an actor uses, and
constants of other packages. A plan for a method in `queue_linux.go`
builds only on Linux, so keep the test that calls it in a file for Linux
too. For a method that differs by system, generate one output for each
with `-out`. The output holds the values of constants rather than their
names. If one of them depends on the size of `int`, as `strconv.IntSize`
does, the output builds only for architectures with that size.

Use `-explain` to check support without writing files. It excludes the
same output file, so a stale `schedtest_gen_test.go` does not affect the
report. `schedtest explain .` prints the same report, and
`schedtest explain -native Queue .` checks the methods a [native
wrapper](#wrap-a-native-method) would cover.

## Compile a scenario

A scenario can also be compiled on its own. This is the [last seat
race](goroutines.md#mark-the-steps) from the native runner guide. The
compiler captures plain shared variables, so the scenario keeps the
number of seats sold itself instead of calling `Flight`. Put it in
`seats_sched_test.go` and mark it with `//schedtest:scenario`.

```go
package seats

import "github.com/loov/schedtest"

//go:generate go run github.com/loov/schedtest/cmd/schedgen

const seats = 1

//schedtest:scenario
func LastSeat(s *schedtest.Scenario) {
	var sold int
	s.Group("customer", 2, func(a *schedtest.Actor) {
		if sold == seats {
			return
		}
		a.Step("book")
		sold++
	})
	s.Invariant(func() bool { return sold <= seats })
}
```

Run `go generate`. Choose one of these calls in the test.

| Call | What runs |
| --- | --- |
| `schedtest.Test(t, LastSeat, schedtest.Options{})` | The original actors as goroutines |
| `newLastSeat().Test(t, schedtest.Options{})` | Copies of the generated state |
| `newLastSeat().Replay(t, schedtest.Options{})` | Generated actors as goroutines |

All three find the double booking. To fix it, check and book in one
step. See the [saved page hit comparison](../internal/ssac/testdata/baseline/race_replay.txt)
for an example that runs both engines.

### What the compiler can capture

- Declare shared variables before registering actors. Start with zero
  values of an integer type, `bool`, `string`, a named version of these,
  or a struct or fixed array built from them. A struct cannot have
  embedded or blank fields.
- Use inline functions with `Go` or `Group`, or put one `Go` inside
  `for range N`. Names and group sizes must be constants.
- Each actor starts at a step named after it, as with native `Go`. Give
  `Step` and `Choose` literal labels and `Choose` a positive literal
  count. Each predicate must contain a single return expression.
- For a bounded slice, use `items := make([]int, 0, 4)` in setup. The
  model supports indexing, `len`, `cap` and `items = append(items, value)`.
  Exceeding capacity fails the model.

### Channels and select

The [job result example](../examples/selectcase/selectcase_sched_test.go)
now runs through compiled SSA. Its [old generated plan](../internal/ssac/testdata/baseline/selectcase_plan.txt)
remains available for comparisons. It races a send against cancellation.
Each ready case is a separate choice. A default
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
symmetry reduction. See `QueuedResult` and `Stream` in the job result
example.

## Compile individual actors

Mark a function with `//schedtest:actor`. Give it a `*schedtest.Actor`
and a pointer to a named state struct. A method on that struct may take
zero arguments or one `*schedtest.Actor`. Begin with a scheduling point
or lock acquisition. See [ReturnItem](../examples/counter/counter_sched_test.go).

Static helpers with matching arguments and no results can suspend.
The generated frame holds a program counter and the locals needed after
the next scheduling point, including those in the caller. Locals may be
integers, strings, booleans or named versions of these types. Shared
fields can also contain nested structs and arrays.

A pointer such as `entry := &w.Accounts[i]` stores the index into the
fixed array. The array must be a field of the world itself, not of a
struct or array in it such as `w.Bank.Accounts` or `w.Rows[0]`. Use the
pointer only to dereference the element or select a field.
Avoid pointers to locals, arbitrary heap aliases and recursion.
Generated code calls built-ins such as `len` and `max` by name. In
every mode, schedgen rejects a package-level declaration that redeclares
a predeclared identifier the generated code refers to, and reports it at
the declaration. Other predeclared names, such as a test helper `max`
that no generated code calls, are fine.

Use `//schedtest:atomic Ledger.deposit` in the test to run a method
inside one step. For a test helper, you can also put `//schedtest:atomic`
immediately above its declaration. The method can take arguments, use
defers and early returns, and return multiple scalar results to locals.
It must terminate. The plan calls the method as written on a copy of the
world, so the compiler checks the method and everything it calls in the
package. It refuses package variables, goroutines, channels, locks,
atomics, iteration over a map, and calls of other packages apart from
ones that depend only on their arguments, such as `strings`, `slices`
and `fmt.Sprintf`. The method can read the variables of such a package, as
in `strconv.ErrRange` or `unicode.Is(unicode.Han, r)`, but cannot copy one
that leads to data which code could change. It cannot print the address of
a value either, since each copy of the world has its own. The compiler
assumes the method may change any shared field. See
[the saved ledger test](../internal/ssac/testdata/baseline/ledger_checks.txt).

### Combine actors

Add a separate directive to build a plan from named actors.

```go
//schedtest:scenario Contended Result.Wait*2 Result.Set*2
//schedtest:scenario Timed Result.Wait Result.Set@1ms Result.Set@2ms
```

These [saved result plans](../internal/ssac/testdata/baseline/mailbox_checks.txt) generate
`newContended()` and `newTimed()`. The duration suffix starts one actor
after a positive delay. The deadline and callback are separate choices.
Generated timers support neither cancellation nor reset.

- A `sync.Mutex` becomes a controlled lock. An actor can defer an unlock
  immediately after its initial lock. A `sync.Cond` uses the mutex that
  the package assigns to its `L` field, as in `b.ready.L = &b.mu` or
  `b.seen.L = b.rw.RLocker()`. Without such an assignment it uses the
  world's only `sync.Mutex`. The compiler rejects any pointer to the
  condition, such as `&b.ready`, since code that holds one may set `L`. It
  also rejects code that sets `L` by copying a condition, or to the mutex
  of another value than the one that holds the condition. A notified waiter
  competes to reacquire its lock. Signal and Broadcast must hold that
  lock, unlike `sync.Cond`. Synchronized plans support up to 64 actors.
- The [worker pool example](../examples/barrier/pool_sched_test.go) uses
  a writer-preferring `sync.RWMutex`, one generation of a `sync.WaitGroup`, a nonblocking
  inline `Once.Do` callback and typed atomics. Set the wait group count
  in `plan.Initial`. Use separate statements for atomic operations on
  Bool, Int32, Int64, Uint32 and Uint64. Each `RWMutex.TryLock` and
  `TryRLock` is a step of its own, so other actors can run just before it,
  and needs a local for its result. If the package calls either one, each
  `RWMutex` unlock is also a step of its own, including a deferred one and
  the unlock at the start of a `Cond.Wait`. A try-lock can then run just
  before the lock becomes free.
  A `sync.Counter[int64]` or `sync.Counter[uint64]` field takes `Add`
  and `Value` the same way.
- A function field assigned once in the package from `sync.OnceFunc`,
  `OnceValue` or `OnceValues`, as in `p.open = sync.OnceFunc(p.connect)`,
  runs like an inline `Once.Do`. Pass a function literal that uses the
  world or a method of the world, and finish it within one step. Name the
  world by the same variable on both sides, and do not point that variable
  at another world later. The compiler rejects a package that may copy a
  world with such a field or an `L`, since the copy still uses the
  original. Assigning, passing or returning a variable that holds the
  world copies it, and so do `append` and `copy` on a slice of worlds, a
  named result, a variable of a `for` clause and a conversion to another
  struct type. A generic function or type that takes the world itself as
  its type argument may copy it, apart from `atomic.Pointer`. A
  method with a value receiver copies it too, also when the package calls
  it through an interface. Pass pointers to the world instead. A new value
  such as `World{}` can initialize a fresh variable. An assignment over
  an existing world can clear a OnceFunc or a condition's locker, even
  if the literal omits that field. Assign the binding in the next
  statement when initializing in place. The compiler cannot see code that
  uses reflection or `unsafe` on a pointer to the world. Results must be integers,
  booleans, strings, or structs and arrays of them. A local cannot hold a
  struct or array result, but `plan.Check` can read it. The snapshot
  keeps a OnceFunc field as a bool and the others as
  `schedtest.OnceResult`.

Both engines use `plan.Initial`, `plan.Check`, `plan.CheckTransition`,
`plan.Terminal` and `plan.Eventually`. `plan.Replay` refuses a plan with
`Responses`. Start synchronized replay with fresh frames, unlocked
mutexes, empty waiter sets and pending timers. Include the history used
by checks in the state.

The [saved warehouse test](../internal/ssac/testdata/baseline/counter_frames.txt) shows how to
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
	new(incrementFrame).Run(a, &world)
})
```

The frame tracks private locals. Set `r.State` for the shared data.
Mark a struct with `//schedtest:state` or name an existing type on the
command line.

```sh
go install github.com/loov/schedtest/cmd/schedgen
schedgen -in queue.go -out queue_state_test.go -state Queue -omit 'mu,items[].wake'
schedgen -out state_test.go -state Queue,reader,writer -omit Queue.mu
```

For `q *Queue`, set
`r.State = func(s *schedtest.State) { encodeQueue(q, s) }`.
The encoder visits nested structs, arrays, slices,
integers, strings and booleans. It records a slice's nilness, length and
capacity. Regenerate after changing the input. See [what to include in a
snapshot](goroutines.md#decide-when-paths-can-merge).

Qualify omitted fields by type when generating several encoders together.

Give the encoders their own file with `-out` if the package also has
`//schedtest:scenario` directives, since plans and encoders come from
separate runs of `schedgen`. `schedtest` keeps encoders and native wrappers
that the tests use from `schedtest_gen_test.go` and adds the plans beside
them.

### Wrap a native method

```sh
schedgen -in . -native Queue -explain
schedgen -in . -out queue_gen_test.go -native Queue -state Queue -omit mu
```

For an exported pointer method `q.Pop()` that starts with `q.mu.Lock()`,
the wrapper `scheduledQueuePop(a, q)` offers a step before calling the original
method. Go still controls synchronization inside the call. Supply
`Run.Stop` to release blocked calls. Leave pruning off if you cannot
observe waiter state or caller locals.

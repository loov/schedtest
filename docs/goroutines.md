# Test real goroutines on the native runner

The native runner starts each actor as a goroutine and lets it run
until it reaches a step you marked. Use it through `schedtest.Test` to
check the actual runtime and code the other runners cannot execute.

## Mark the steps

Here two customers try to buy the last seat on a flight. `Available` and
`Book` are each safe to call concurrently, but the caller checks and
books in two calls. Marking a step before each call lets the scheduler
run the other customer in between.

<!-- doccheck: fails -->
```go
package flight

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type Flight struct {
	mu    sync.Mutex
	seats int
	sold  int
}

// Available reports whether a seat is left.
func (f *Flight) Available() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sold < f.seats
}

// Book sells one seat.
func (f *Flight) Book() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sold++
}

func TestLastSeat(t *testing.T) {
	schedtest.Test(t, func(s *schedtest.Scenario) {
		f := &Flight{seats: 1}
		s.Group("customer", 2, func(a *schedtest.Actor) {
			if !f.Available() {
				return
			}
			a.Step("book")
			f.Book()
		})
		s.Invariant(func() bool { return f.sold <= f.seats })
	}, schedtest.Options{})
}
```

The test fails when both customers see a free seat before either books
it. The failure shows the two checks followed by the two bookings.

```text
invariant failed at flight_test.go:40
steps: 0:customer[0]/0, 1:customer[1]/0, 1:book/0, 0:book/0
```

Each number in the replay flag selects the actor that takes the next
step. Go controls what happens inside a step. Give `Flight` a `TryBook`
method that checks and books under one lock.

Register one actor with `s.Go(name, fn)`. An empty name becomes the
registration index, starting with `actor0`. Use `s.Group(name, n, fn)`
for several actors, named `name[0]` to `name[n-1]`. Both take a
`func(a *schedtest.Actor)`.

Every actor waits at a step named after it before `fn` runs, so the
scheduler decides which actor starts first. Inside `fn`, call `a.Step`
or `a.Choose` to add more steps. An actor runs until it blocks, returns
or offers another choice. For schedules inside unmodified methods, pass
the same setup to [`schedtest.Check`](model.md). It uses a registered
plan when available and otherwise interprets the scenario. Call
`schedtest.ModelConfig{}.Check` to always use the interpreter.

- `a.Step("read")` waits for permission to perform the read.
- `a.Choose("write", 2)` lets the scheduler try both variants, 0 and 1.
- `a.Fatal` and `a.Fatalf` stop the path at the first failure.
  Use these inside actors. Go requires `t.Fatal` to run in the test
  goroutine. If an actor calls it, or another method that ends the
  goroutine such as `t.FailNow` or `t.Skip`, the path fails with its
  schedule and an error that names `Actor.Fatal`. An actor may still end
  itself with `runtime.Goexit`, which counts as a return.
- `s.Invariant(ok)` checks the result after each step, once all goroutines
  have blocked or returned.

Each path starts with fresh state in a `testing/synctest` bubble. The
scheduler replays earlier steps to reach the next unexplored branch.
Keep setup, labels and variant order repeatable. A step can wake several
goroutines. Go decides their order, and replay can fail if the choices
or state change along the repeated prefix.

Run these tests serially and outside any other synctest bubble. The
search temporarily sets `GOMAXPROCS` to one. Restoring the previous value
disables automatic `GOMAXPROCS` updates for the rest of the process.

## Blocking calls

Use [`schedtest.Search(t, setup, opts)`](../example_test.go) for direct control over each run.
Register actors and set callbacks in `func(r *schedtest.Run)`. A Scenario
exits cancelled actors at their scheduling points and runs their defers.
With `r.Go`, return when `Step` returns false or `Choose` returns `-1`.

The scheduler calls `synctest.Wait` before it can choose a step or stop
the run. Waiting for a `sync.Mutex` is not a durable block. If an actor
parks at a step holding that mutex and a peer tries to lock it, the
scheduler can wait forever before reaching `r.Stop`. Use `r.NewMutex`
when actors can pause while holding a lock.

For operations that block durably, set `r.Stop` to release them on every exit,
including a failure or a pruned path. The scheduler releases actors
waiting at Step or Choose. An actor or goroutine still blocked after
that fails the path with an error that asks for Run.Stop.

If no actor can run and some remain unfinished, the search reports a
deadlock. Set `r.Blocked` to check an expected wait. To detect missed
wakeups, supply `r.State` and use `r.Nudge` to broadcast to native waiters.
If the broadcast changes the state or makes an actor ready, a waiter
could have made progress earlier.

Use `r.State = schedtest.Locked(&q.mu, encode)` when the snapshot reads
fields protected by `q.mu`. If waiters rewrite scratch space while
checking a predicate, set `r.WakeState` to an encoder that skips it.
Only the wakeup check uses this encoder. Pruning still uses `r.State` and
the wakeup check always compares actor readiness.

## Decide when paths can merge

Begin without `r.State` so the search follows every path. To skip repeated
states, encode everything that can change future choices or checks.
Include pending work, private locals such as the counter's saved value
and any history your checks read. The scheduler already tracks offered
steps, completion, registered frames and controlled synchronization.

```go
r.State = func(s *schedtest.State) {
	s.Add("queue", q, "mu", "opts.Notify")
	s.Add("received", received)
}
```

This skips the mutex and callback. If they affect future behavior, encode
that information separately. The same applies to aliases and observable
data past a slice's length. The snapshot includes slice capacity.

The default key is a 64-bit fingerprint. A collision or missing field can
hide a failure. `Options{Exact: true}` compares the encoded bytes, including
tracked frames and cached fragments. Missing fields still matter.

On a small terminating example, use `Options{Audit: true}` to disable
pruning and compare choices and successors whenever two encodings match.
Audit also recomputes cached fragments to catch missed invalidations.

To cache a rarely changed part, declare `var part schedtest.Fragment` in
setup. In the state callback, call
`part.Append(s, func(s *schedtest.State) { s.Add("queue", q, "mu") })` for
`q *Queue`. Call `part.Invalidate()` on every write.

## Moving native helpers off schedgen

Replace a generated state encoder with `State.Add` and a generated
method wrapper with a helper that calls `Actor.Enter`. In this example
the queue is empty at both calls to `Enter`. The two pending arguments
must give different snapshots or the search can miss one result.

```go
package queue

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type Queue struct {
	mu    sync.Mutex
	items []int
}

func (q *Queue) Add(n int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, n)
}

func add(a *schedtest.Actor, q *Queue, n int) {
	defer a.Enter("Queue.Add", func(s *schedtest.State) { s.Int(n) })()
	q.Add(n)
}

func TestAdd(t *testing.T) {
	var seen [2]bool
	schedtest.Search(t, func(r *schedtest.Run) {
		var q Queue
		r.State = schedtest.Locked(&q.mu, func(s *schedtest.State) {
			s.Add("queue", &q, "mu")
		})
		r.Go(func(a *schedtest.Actor) {
			if n := a.Choose("value", 2); n >= 0 {
				add(a, &q, n)
				seen[q.items[0]] = true
			}
		})
	}, schedtest.Options{Exact: true})
	if !seen[0] || !seen[1] {
		t.Fatal(seen)
	}
}
```

The helper evaluates each argument once. The deferred cleanup keeps
the arguments in the snapshot until the method returns, even if it
blocks. Use `defer a.Enter("Queue.Pop", nil)()` for a call without
arguments. Encode a stable receiver ID if the caller can pick different
queues. Include any other live locals that affect the future.

`State.Add` visits unexported fields, nested structs, arrays and slices.
It distinguishes nil and empty slices and records length and capacity.
Use paths such as `"items[].wake"` for omitted fields. Encode unsupported
values separately. For instance, a stable numeric `uintptr` ID can use
`s.Uint64(uint64(id))`. Process addresses cannot identify the same object
across replays.

The helper also works in plain `go test`. For tests run through the
CLI, the [native overlay](#schedule-native-calls-with-an-overlay) can
insert gates at supported direct calls instead.

## Choose who wakes up

To explore contention explicitly, create a lock and condition during setup.

```go
mu := r.NewMutex("row")
ready := mu.NewCond("ready")
```

In an actor, call `mu.Lock(a)` and `defer mu.Unlock()`. Wait in a loop
with `for !available { ready.Wait(a) }`. Hold the same lock when calling
`ready.Signal(a)` or `ready.Broadcast()`. Signal explores each possible
recipient. Notified actors compete with new arrivals to reacquire the lock.

Only registered actors running one at a time may use these locks. Keep
native tests for the actual synchronization. See [TestGather](../sync_test.go)
and the [result tests](../examples/mailbox/mailbox_sched_test.go).

## Timeouts

Register a one-shot timer with `r.AfterFunc("timeout", d, callback)`
during setup. The scheduler can advance to the earliest pending deadline.
A due callback becomes a runnable actor, so another operation can finish
before the callback acquires its lock. Once the deadline passes,
`timer.Stop()` returns false even if the callback has yet to run.

For other timers, have `r.Delay` return the next positive time increment
or zero if none is pending. The scheduler uses the shorter pending delay.
Advancing fake time alone does not synchronize memory. Protect shared
data and include observable clock values in the snapshot.

The [timer model](../timer_test.go) supports one-shot timers created
during setup. Calls to `time.AfterFunc` keep their usual Go behavior.

## Schedule native calls with an overlay

Put `//schedtest:native` on its own line in a same-package test file.
Run `schedtest explore .`. The command inserts a step before each direct
call like `q.Pop()` inside a `func(a *schedtest.Actor)` literal when the
method synchronizes. That means it, or a function of the package that it
calls, uses a channel, `sync` or `sync/atomic`. Replay uses the same overlay.
Plain `go test` runs the source as written, without the inserted steps.

The receiver must be a variable. The method must have a pointer receiver,
a fixed parameter list and no type parameters. A call gets one step, for
the first operation of the method. The overlay leaves the method body
alone, so Go decides which native waiter runs after a broadcast and what
runs between two operations of one method.

The command stops with an error at anything else in an actor that may
run a function of the package that synchronizes, since it would run
without a step. That covers method values and expressions, helpers,
interfaces, function values, nested function literals, `go` statements
and actors that are declared functions. It also covers a method that
synchronizes in more than one function that it calls. A method that
starts by taking a lock can call helpers that wait or use atomics, but
not one that takes another lock. A method that does not synchronize runs
without a step. So do operations that the actor performs itself, such as
`<-done` or `mu.Lock()`, and calls of other packages. Put an `a.Step`
before those.
The check looks at names and argument counts, so it can refuse an
interface or a function value that never leads to such a method. Move
those tests to a file without the directive and add the steps by hand.
It includes the methods that another package may call on an argument, such
as `String` for `fmt.Sprint`, `Unwrap` for `errors.Is`, `ReadFrom` for
`io.Copy` and `MarshalJSON` for `json.Marshal`, also on the fields and
elements that `encoding/json` visits. For a package that the check does not know, that is every
exported method of a value passed as an interface or a type argument, and
of everything that its exported fields, elements and pointers lead to. It
cannot see other calls through reflection, calls on a value that another
package kept from an earlier call, or calls that a type of another package makes
when an actor uses it through an interface of this package.
Setup and checks outside the actors can call the methods in any way. The
command also rejects directives in external `package x_test` files.

With `Run.State`, a call records its location, scalar arguments and visible
scalar locals declared inside the actor. Scalars here are integers,
booleans and strings. Include any other values that affect the future in
your snapshot, including captures, receiver identity and mutable callback
state. Use `Audit` on small cases to check your snapshot.

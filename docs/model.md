# Test existing methods on the compiled model

The compiler turns a scenario into a machine. Each actor runs to a
[scheduling point](#what-runs), where the search can save its state
and try another actor. The [counter test](../examples/basic/counter_test.go)
shows how to call an existing method from two actors.

## Setup and inputs

Create shared state inside setup. Actors and callbacks can capture
that state. Use a named setup function or put each inline scenario on
its own line. Keep invariants read-only. They run after each step, but
not between setup and the first step. Every runner does the same.

Declare the scenario in a function without type parameters. The test
binary does not tell the model which type arguments an enclosing
generic function or method got, so it refuses a literal inside one.
Calling generic code from the scenario is fine, as in
`queueScenario[uint8](s)`.

Use the `*Actor` passed to each actor function for its scheduling
points. Do not copy the Actor. Register actors and checks on the
Scenario that setup receives. The compiled model treats its
embedded `*Scheduler` as an opaque handle.

Call `Check` or `ModelConfig.Check` inside `Run`. Both use compiled SSA.
Choose the boundary according to which settings you need.

| Settings | Where to select them |
| --- | --- |
| `Mode`, resource limits, `ReusePools` and ordinary `SharedMemory` | Inside the `Run` callback |
| `Overlay`, `Replace`, `Reject`, `Yield`, `Sentinels`, `FreshGlobals`, `Pools` | Declare each combination with [RunWithVariants](compiled.md#declaring-source-variants), including its `SharedMemory` setting. Select it inside the callback. |
| Source variants for a package of model tests | Pass each config and owner to [CompiledTestMain](compiled.md#compile-a-test-package). |

Use `schedtest.Both(t, setup)` inside `Run` to run the same setup in
`native` and `model` subtests. Their schedules have different steps.

Setup may capture a `*testing.T` for `Helper`, `Error`, `Errorf`,
`Fatal` and `Fatalf`. The model preserves nil handles and aliases of the
test parameter when it can trace a single initializer. A handle passed
to a helper can still report failures when its callers agree on
whether the argument is nil. If the scenario compares an unknown
handle or captures a reassigned one, compilation fails. Move
the comparison into the test or pass its result as a case input.

The compiled model stops at the first failure,
so `Error` and `Errorf` end the actor like `Fatal`. Messages show the
values of numbers, strings and booleans. For composite values, pointers
and channels they show the type name. The model does not call String
or Error methods written in Go. Built-in errors, such as those from
`errors.New` or `fmt.Errorf`, print their text. A custom error prints
its type name, such as `(*example.com/pkg.MyError)`, and a configured
sentinel whose text the model cannot find prints its configured name. A
named type such as `time.Duration` prints its underlying integer. A
mistake in the format prints Go's diagnostic, such as `%!d(BADINDEX)`. A
message too large to build prints its format or the type names of the
large operands. For tests shared with the native runner, use the [actor
methods](goroutines.md).

## Table tests

Use [CheckCase](first-test.md#vary-the-input) to pass each input into
setup explicitly. This lets the test vary an input without capturing
the outer loop variable.

Inputs can contain numbers, booleans, strings, arrays and structs.
Fields of `sync`, `sync/atomic` and `time` types must hold their zero
value.
A pointer input copies its target into the model. If the pointer has an
`Invariant() bool` method, the model checks it after each step.
[See a struct example](../internal/modeltest/case_test.go). Use `schedtest.CompileCase`
for direct control over the search.

## What runs

Keep the Go source available when running a test binary. The model
loads the package, runs setup and saves the state at each scheduling
point. See [how it copies state](architecture.md#managed-state-storage)
for details.

The model reads the files the test binary was built from. It takes
the build tags, the race detector and the platform from the binary. The
binary does not record `-modfile` or `-mod=mod`, so set them for plain
`go test` with `GOFLAGS` and an absolute path, for example
`GOFLAGS=-modfile=$PWD/ci.mod go test ./...`. The
[schedtest command](replay.md) passes its flags on. With plain `go test`,
put `-overlay` in `GOFLAGS` with an absolute path to the overlay file
and use absolute paths in its replacement map. The go command also takes
relative ones and resolves them in the directory it was started in, but a
test binary does not know that directory, so the model refuses
them. The model cannot see an `-overlay` passed only on the command line.

Each actor waits for the scheduler to start it. The scheduler can
switch actors at a lock attempt, a try-lock, a condition wait, a choice
of whom to signal, `WaitGroup.Wait`, `Once.Do`, a channel operation, an
atomic operation, a `sync.Map` call, a sleep, `runtime.Gosched`, an
explicit `Step` or `Choose`, or the end of the actor. It can also switch
right after a `go` statement or `WaitGroup.Go`, and at `Get` and `Put` of
a `sync.Pool` with `ReusePools`.

Some operations get a switch point before them only when the actor has
already acted in the same step. These are `close`, a context cancel, the
stop function of `context.AfterFunc`, `Cond.Wait`, `Broadcast`, `Stop`
and `Reset` of a `Timer` or `Ticker`, `WaitGroup.Go`, a `WaitGroup.Add`
that raises the counter and `History.Begin`. It makes no difference
whether the call is deferred. The clock does not move while an actor
waits to stop or reset a timer or to stop a context callback, so one
that is started and stopped in one go never expires in between. An act
is anything that others can observe, such as an atomic store, an unlock
or starting a timer. It is also anything whose result others can change,
such as an atomic load, a failed try-lock, passing `WaitGroup.Wait`, a
select that takes its default, `len(ch)`, a nil `ctx.Err()` or
`time.Now`. A read by a [snapshot or `old`](contracts.md#evaluation) is no
different. After `if !stopped.Load() { close(ch) }`, another actor can set
`stopped` and still find the channel open.

An operation that only lets others run gets the same switch point when
something can observe it. For `Unlock` and `RUnlock` that is a call of
`TryLock` or `TryRLock` in the scenario or a contract that reads the
state of a lock. With `Held`, `RHeld` or a [lock
order](contracts.md#lock-order), only the release of a lock that another
actor holds gets one. `Done`, any other `Add`, the end of a function
that `WaitGroup.Go` runs and the end of `Once.Do` get one if a contract
calls `Count`, `Done` or `Waiters`.

When `RWMutex.TryLock` is reachable, the model can switch actors
while `Lock` or `TryLock` holds the internal writer mutex before it
checks for readers. It can also switch after `Unlock` admits readers
but before it releases the writer mutex. In both windows `TryLock`
can fail while `TryRLock` succeeds.

Passing `Once.Do` and receiving from a closed channel are not acts,
since the step could as well start later. Neither is taking a lock,
unless a try-lock or a contract can see it, so `mu.Lock(); close(ch)`
stays one step in most scenarios. Enable `SharedMemory` to schedule ordinary
loads and stores separately.

Some combinations still run as one step. A `ctx.Err()`, `context.Cause`,
`len(ch)` or `s.Waiters` reads its value in the same step as the
operation before it. The same goes for calls that read the clock, which
include those that start a timer or derive a context with a deadline. An
`Unlock` that only `s.Can` could observe gets no switch point. A contract
gets one after an act if it [may](contracts.md#evaluation) take a lock, read
an atomic or, with `SharedMemory`, read a shared variable. Otherwise it runs
in the step of the operation before it, up to a lock that another actor
holds, where it waits.

Use `ModelConfig{SharedMemory: true}` to also stop before ordinary loads
and stores on the modeled heap. For example, two increments can both
read the old count before either writes. The model resolves
aliases at each access and skips stack locals. Escaped private data may
add extra steps. Bulk operations, maps and library intrinsics still run
as units, in the same step as the operation before them. The loads and
stores of the model's own versions of library code, such as `sync.Map`,
are not steps either, while a callback, a `Locker` or an error method
that such code calls keeps its steps. A load or store of a struct, array
or string is one step, so torn reads of multi-word values are outside
this mode. This mode checks assertions under sequentially consistent
interleavings. Run `go test -race` on [tests that use real
goroutines](troubleshooting.md#when-should-i-run-the-race-detector).

A condition wait releases the mutex and must reacquire it after a wake.
Signal can select any current waiter. Broadcast wakes them all.
Use `s.Waiters(cond)` to count actors still waiting for a notification.
A notified actor leaves that count before it reacquires the lock.
This observation requires the compiled model without reductions
or native projection.

The clock can jump to the earliest pending deadline even while an actor can
run. An expired AfterFunc callback runs as a separate actor. Stop and
Reset report whether the timer was still pending. If a callback is
due immediately, its dispatch races with Stop and Reset even without
a clock advance. Reset can overlap a previous invocation.

On failure, the replay shows call sites, named live scalar locals,
blocked calls and changes to setup fields. Objects allocated later can move in
memory, so the report omits them from the field list.
Use [replay](replay.md) to reproduce a failure. For programmatic
searches, `schedtest.Compile(setup)` returns a `schedtest.Machine[schedtest.ModelState]`.
Its state IDs are local to that machine.

## Try an operation without changing the state

Use `s.Can` to check that an operation could succeed even when no
actor happens to call it. The compiled model calls the function
on a private copy and discards all writes, including notifications.
For instance, an eligible reader should be able to rejoin immediately.

```go
retry := func() bool {
	_, ok := ring.Rejoin(id)
	return ok
}
s.Invariant(func() bool {
	return !eligible() || s.Can(retry)
})
```

The result is false if the function returns false, tries to acquire a
held `sync.Mutex`, waits on a `sync.Cond` or needs the mutex held by
a context canceling its children. A panic fails the test.
If the caller already holds a lock, probe the method that assumes the
lock is held. Guard expensive probes with the relevant precondition.

Keep the probe deterministic. It cannot run other actors, wait for
time, communicate on channels or choose between outcomes. Use the
compiled model without native projection. Probes can read scratch
words written earlier in the current step. A probe's writes never make
an unreadable scratch word readable by its caller.
[Transition and progress checks](search.md#check-transitions) also
support read-only observations of the scenario. A Transition observation
must contain only booleans, integers, strings, times, or structs and
arrays of those. A reference into one state can point elsewhere in the next.

## Scope

The compiled model supports the subset of Go below. Compilation
lists anything else with its source location and call path, so an
unsupported test fails before the search starts. [External
calls](#external-calls) shows how to replace a call the runner cannot
execute.

- Same-module functions and methods, closures, ordinary returns and
  defers, numeric and string operations, structs, arrays, pointers and
  slices. An `int`, `uint` or `uintptr` has the width of the platform
  that runs the test. Slice growth uses doubling or the requested size,
  whichever is larger. Avoid tests that depend on the allocator's choice
  of capacity. Floating-point and complex operations use the host's Go
  arithmetic at the operand precision and round after each operation. Go
  may fuse `x*y + z` and round once on some platforms (arm64, loong64,
  ppc64, riscv64, s390x and amd64 with `GOAMD64=v3`), so exact float
  comparisons can differ there. An explicit conversion, as in
  `float64(x*y) + z`, prevents the fusion. String ranges yield byte offsets and
  decoded runes, including a replacement rune per invalid byte.
- Operands in the order that the gc compiler uses. Go runs the calls and
  receives of a statement from left to right, but does not say when it
  reads a variable, field or element relative to them. The compiler reads
  most of them after the last call, so in `r.n + <-done` a write by another
  actor during the receive counts, and so does a write by `f` in
  `r.n + f()`. For some operands the choice depends on inlining or on build
  flags such as `-race`. Examples are map lookups and structs converted to
  an interface. When a later call or receive changes such an operand, the
  path fails as a model limitation that names the line. An operand that
  nothing changes meanwhile is fine. Assign the operand to a variable in a
  statement of its own to fix the order.
- `sync.Mutex`, `sync.RWMutex` lock, unlock and try-lock operations,
  `RWMutex.RLocker`, calls through `sync.Locker`, `sync.Cond` with any
  Locker, `sync.Once.Do`, `sync.OnceFunc`, `sync.OnceValue`,
  `sync.OnceValues` and `sync.WaitGroup` Add, Done, Wait and Go. Cond.Wait
  on a Locker other than a `*sync.Mutex` joins the wait list and then
  calls Unlock, which can block. An Unlock that waits on a condition of
  its own or ends the actor there fails as a model limitation. Wait
  locks whatever `c.L` holds at the wakeup. Giving `c.L` a held lock
  after that, which races with the read in Go, fails as a model
  limitation.
  A `go` statement evaluates arguments in the parent and starts a
  separate actor. Only the registered actor can call `Step`, `Choose`
  or `ChooseNamed` on its handle. A child can call `runtime.Gosched`
  to yield without borrowing the parent's handle. Children of `go`
  statements, `WaitGroup.Go` and `context.AfterFunc` share the slots set
  by `ModelConfig.Goroutines` (eight by default, at most 1024).
  Returning frees a slot. Use a closure for builtins without direct
  support. A wait group may count up from zero again only after every
  `Wait` it released has returned. When an `Add` or `Go` comes earlier,
  Go can panic with `WaitGroup is reused before previous Wait has
  returned` or `WaitGroup misuse: Add called concurrently with Wait`. The
  model has neither panic. A released `Wait` that has not run yet waits
  for the counter to reach zero again, so the search passes or reports a
  deadlock.
- Integer functions in `sync/atomic`, typed integers, `atomic.Bool`,
  `atomic.Value` and `atomic.Pointer[T]`. Operations in actors are sequentially consistent
  scheduling points. Setup and invariant reads run without yielding.
  The pointer functions support round trips through `unsafe.Pointer`
  for one concrete pointer type per scenario. Pointer arithmetic
  and integer casts of pointers are outside the model. Use concrete
  type assertions on values returned by `atomic.Value.Load`.
  When `atomic.Value.CompareAndSwap` matches a previously stored value,
  another actor can run before the final pointer comparison. Storing
  an equal value in a different box can make the swap fail. Storing
  the original interface again preserves its data pointer. The model
  approximates how Go shares storage for literals and small values.
  Compiler optimizations can change which conversions share a box.
- Every `sync.Map` method. Each call is one scheduling point like an
  atomic operation, and Range reads each key in a step of its own.
  Range visits keys in a fixed order, so a program that depends on
  the order is checked with that order only.
- `sync.Counter` over 64-bit integer types, from Go 1.28. Add and Value are
  scheduling points like atomic operations. Go allows Value to observe
  any subset of concurrent additions. For example, if one actor adds
  1 then 2, a concurrent Value can see just 2 in Go. The model
  explores only 0, 1 and 3. Float counters and narrower integers are
  unsupported.
- `runtime.Gosched` yields to the scheduler. `runtime.Goexit` runs the
  actor's deferred calls and ends it. The integer functions in
  `math/bits` and the functions `math.NaN`, `math.Inf` and
  `math.Copysign` execute without yielding. The model runs `bufio`,
  `bytes`, `cmp`, `io`, `maps`, `path`, `slices`, `sort`, `strings`,
  `container/heap`, `container/list`, `container/ring`, `unicode/utf16`
  and `unicode/utf8` from their Go source, and also
  `golang.org/x/sync/errgroup` and `golang.org/x/sync/semaphore` when
  the module requires `golang.org/x/sync`. A function that reaches
  reflection or the runtime, such as `sort.Slice`, fails compilation.
  `maps.Clone` and the methods of `strings.Builder` have models of their
  own. Writing to a copy of a used Builder panics as in Go.
  `slices.Grow` retains the old contents up to capacity. Strings convert to and
  from byte and rune slices. Byte slices also support append and copy
  from strings. `unsafe.Slice` can view
  elements of one tracked allocation through `unsafe.SliceData`.
  `unsafe.StringData` makes a private copy for read-only access. Avoid
  relying on string pointer identity.
- Tracing is disabled. `trace.IsEnabled` returns false, `trace.NewTask`
  looks up the parent task and returns a context containing the new
  task. `Task.End` has no side effects.
- For a package-level `sync.Pool`, set `ModelConfig.Pools` to map the
  global's qualified name to `schedtest.Replacement(factory)`, where
  `factory` has signature `func() any`. Use an empty name for nil
  `New`. Only direct calls to Get and Put are supported. Run once with
  `ReusePools` false to discard all puts and again with it true to
  retain the last non-nil put until the next get. These policies cover
  two possible reuse patterns.
- Buffered and unbuffered channels, close, comma-ok receives and select.
  Each ready case and waiting partner is a choice. An empty buffer
  can deliver directly to a waiting receiver. A full buffer can take a
  waiting sender's value in the same step as a receive. A select with a
  default can also take the default when only a parked unbuffered partner
  is ready, because Go may not have queued that partner yet. Setup must
  not block or select among multiple ready cases.
- `context.Background`, `TODO`, `WithValue`, `WithoutCancel`, `WithCancel`,
  `WithTimeout`, `WithDeadline`, the corresponding cause constructors,
  `Cause`, `AfterFunc` and the resulting Value, Done, Deadline, Err and cancel calls.
  A cancel function can be stored as a plain `func()` or `func(error)`,
  but converting a plain function to a cancel function type fails
  compilation.
  Same-module context wrappers support method calls and type assertions.
  Derive new contexts from a modeled parent.
  Contexts canceled before the first call to Done share a closed channel.
  Deriving a cancellable child or registering an AfterFunc observes the
  parent channel. Read-only invariant and contract checks leave the
  channel unobserved.
  After explicit cancellation or deadline expiry, another actor can
  receive from `parent.Done()` and still see `child.Err() == nil`.
  Wait for `child.Done()` before relying on the child's cancellation.
  A previously registered AfterFunc can still be stopped after
  Done closes. Once dispatched, its callback can run before the walk
  reaches the children. The model dispatches the parent's
  callbacks together and visits the remaining descendants in one
  step. Walks in unrelated trees can finish in either order.
  The model can miss interleavings between siblings or between
  successive generations of children. A cancel call waits for the
  walk to finish before returning, as does `context.Cause(parent)`
  when the parent is already canceled. A call to Cause that would
  wait in an invariant or contract reports a limitation. In a Can
  probe it makes the probe return false.
  When a parent and child have the same deadline, the model cancels the
  parent first and the child inherits its cause.
  In Go the child timer can fire first and supply its own cause.
- Same-module concrete methods called through nonempty interfaces.
  Map keys can be numbers, strings, booleans, pointers, channels,
  interfaces, or structs and arrays of integers, strings and booleans.
  Range visits sortable keys in sorted order, field by field for structs.
  `time.Time` keys sort by instant. Pointer, channel, interface, float and
  complex keys keep insertion order, as do keys containing a
  `runtime.TypeAssertionError`.
  A range saves the keys at entry and reads each current value when it
  reaches that key. It skips missing keys and keys absent at entry. If a
  saved key is deleted and reinserted before its turn, the range sees its
  new value. Other Go iteration orders are outside this model.
- `time.Now`, `time.Since`, `time.Until`, `Time.Add`, `Time.Sub`,
  `Time.Before`, `Time.After`, `Time.Equal`, `Time.Compare`,
  `Time.IsZero`, the integer `Duration` methods, `time.Sleep`, `time.AfterFunc` and the Stop and Reset
  methods of `Timer` and `Ticker`. Channels from After, NewTimer, Tick
  and NewTicker use logical time. Stop and Reset discard a value that
  was sent but not received, as Go does for every module that can
  require schedtest. A `GODEBUG` setting of `asynctimerchan`, which Go
  1.27 removed, is not read. Go 1.28 checks for copies of initialized
  timers and tickers. On older Go versions the model reports a limitation
  when Stop or Reset receives a copy without its own runtime timer.
  The zero Time lies long before the start of the clock, as it does
  natively, so `time.Since` of it returns the longest Duration. The
  clock ends about 270 years after its start. Deadlines beyond that
  point expire at the last tick, but Deadline still reports the requested
  time. Time arithmetic keeps instants beyond that tick distinct. The
  model supports up to about nine years after the zero Time, and
  from nine years before the clock starts to about 560 years after it
  starts. Add outside those ranges reports a limitation.
  Idle tickers skip ticks until a receiver waits or another deadline
  advances the clock.
- Compare errors with nil, package-level `errors.New` sentinels or
  the exported `io` errors such as `io.EOF` and `io.ErrUnexpectedEOF`.
  Use `errors.New`, `Join`, `Unwrap`, `Is` and `fmt.Errorf` with at most
  one plain `%w` (no flags, width or precision). A nil or missing `%w`
  operand produces Go's formatting diagnostic and unwraps to nil.
  `fmt.Sprintf`, `Sprint`, `Sprintln` and
  `Errorf` format strings, booleans, numbers, nil and modeled errors.
  `Sprintf`, `Sprintln` and `Errorf` call the `Error` method of a custom
  error with `%v`, `%s`, `%q`, `%x`, `%X` or `%w`. Other operands with
  methods such as `String`, custom errors in `Sprint`, custom errors
  with a `Format` method, nil pointers to custom errors, `Error` methods
  that panic, `%w` for a non-nil non-error operand, the verbs `%p` and
  `%#v`, and explicit operand indexes fail as limitations.
  A [typed snapshot](architecture.md#execution) can use `%T` in a
  simple constant `Sprintf` format with scalar arguments. Managed frames
  report a limitation for `%T`, including when `MaxInstructions` selects
  that layout. Both layouts print Go's diagnostic for a plain mismatched
  verb such as `%s` on a named integer without methods. Adding a flag,
  width or precision to that mismatch reports a limitation.
  `errors.Is`, `As`, `AsType` and `Unwrap` call the `Is`, `As` and
  `Unwrap` methods of custom errors in the tree. Failure messages and
  the text of `errors.Join` do not call the `Error` method of a custom
  error. `context.DeadlineExceeded` and `os.ErrDeadlineExceeded`
  satisfy `net.Error`, and their `Timeout` and `Temporary` return true.
  Keep invariants read-only. An unrecovered panic ends the path.
- Four concurrent timer callbacks, a heap of 1,048,576 words and the
  same limit per actor stack. The model allows up to 64 MiB per string,
  64 MiB across the operands of one `fmt` call and 256 MiB of interned
  program text. Each function has a 64 MiB limit on its register
  liveness table. An actor can run 1,048,576
  instructions between scheduling points and nest 128 calls by default.
  `ModelConfig.MaxHeapWords`, `MaxInstructions` and `MaxCallDepth` change
  the heap, instruction and call limits. The stack limit stays fixed.
  Raising the heap limit can be expensive in modes that copy the entire
  heap. Exceeding a limit fails the search with a `model:` error.

A path that reaches an operation the model cannot execute, exceeds
one of these limits or hits an internal model error returns a
`schedtest.Limitation` wrapped in the `*Failure`. Use
`errors.As(err, new(schedtest.Limitation))` to tell "the model cannot run
this" from a scenario failure. A limitation is never minimized, and
`Failure.Matches` and `SourceMutation.Run` do not count it as a
reproducible failure. `Compile` returns the same type when setup or an
invariant after it reaches a limit. Panics in the scenario remain a `Fault`.

The model decodes the first UTF-8 rune and checks its completeness
on the host, reading at most four bytes from a modeled slice.
It supports `strconv.Itoa`, `strconv.FormatBool`, `strconv.FormatUint`,
`strconv.Quote`, `strconv.QuoteRune` and a subset of
`strings`, including `HasPrefix`, `Index`, `TrimSpace`, `Cut`, `Split`, `SplitN`,
`Fields` and `Join`. See [the full list](../model_strings.go) in
`stringFunctions`. Other string functions run from source when their
dependencies are supported. A `syscall.Errno` works as an error, with
its `Error` text, `errors.Is` and `errors.As`. `errors.Is` matches it
with `os.ErrPermission`, `os.ErrExist`, `os.ErrNotExist` and
`errors.ErrUnsupported`, which must be listed in
`ModelConfig.Sentinels`. A deferred function can `recover` a value
passed to `panic`. The function that deferred it then returns normally,
and `sync.Once.Do`, `OnceFunc`, `OnceValue` and `OnceValues` treat a
panicking callback as Go does. A deferred function can also recover a
runtime error, such as a nil dereference, an index out of range, a
failed type assertion or a write to a nil map. The recovered value is a
`runtime.Error` with Go's text. Each failed type assertion yields a
fresh `*runtime.TypeAssertionError`. Bounds errors, arithmetic errors
and channel errors have distinct types. For `panic(nil)` the recovered
value has type `*runtime.PanicNilError`. Both runners reject
`GODEBUG=panicnil=1`. A misused library call, such as a negative
`sync.WaitGroup` counter or a zero ticker interval, panics with a string
as in Go. Errors that are fatal in Go, such as unlocking an unlocked
mutex, end the path and cannot be recovered. Arbitrary external calls are outside this subset. Use the
[native runner](goroutines.md) to exercise runtime behavior. Keep
ordinary Go tests alongside these scenarios.

## External calls

Compilation lists unsupported operations with their source locations
and call paths. This session store formats IDs with `strconv.FormatInt`,
which has no built-in model, so a plain `Check` fails with

```text
model: sessions_test.go:22: unsupported external call strconv.FormatInt
        TestSessions$1 → TestSessions$1$1 → (*Sessions).New
```

To model a deterministic result, define a function in the test package
with the same signature and name it in `ModelConfig.Replace`.

`Pools`, `Replace`, `Reject`, `Sentinels` and `Yield` spell a name as
`package.Name` in the scenario's own package, for example `queue.backoff`
or `queue_test.pool`, and as `import/path.Name` in any other package,
for example `strconv.FormatInt` or `example.com/store.Conn.Close`.

If the scenario rules out a call entirely, list its direct target in
`ModelConfig.Reject`. For example, a test with an in-memory pipe can reject
a socket-only method. Reaching it fails the search. A misspelled or stale
target fails compilation.

```go
package sessions

import (
	"strconv"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// Sessions hands out session IDs such as "s1" and "s2".
type Sessions struct {
	mu   sync.Mutex
	next int
	ids  map[string]bool
}

func (s *Sessions) New() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	id := "s" + strconv.FormatInt(int64(s.next), 16)
	s.ids[id] = true
	return id
}

// itoa stands in for strconv.FormatInt. The scenario numbers at most nine
// sessions.
func itoa(n int64, base int) string {
	digits := [...]string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"}
	return digits[n]
}

func TestSessions(t *testing.T) {
	cfg := schedtest.ModelConfig{
		Replace: map[string]string{"strconv.FormatInt": schedtest.Replacement(itoa)},
	}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}, func(t *testing.T) {
		cfg.Check(t, func(s *schedtest.Scenario) {
			sessions := &Sessions{ids: map[string]bool{}}
			s.Group("login", 2, func(*schedtest.Actor) { sessions.New() })
			s.Invariant(func() bool { return len(sessions.ids) == sessions.next })
		}, schedtest.Options{})
	})
}
```

The replacement applies only to this compilation. Check that the
substitute covers every input the scenario can reach. Unused entries
and signature mismatches fail compilation.

For a method, use `"import/path.Type.Method"` and give the replacement
the receiver as its first parameter. For methods in the scenario
package use the package name in place of its import path. Calls into
other modules require a replacement or a built-in model, unless the
package has [contracts](contracts.md#contracts-in-other-modules).

Declare `ModelConfig.FreshGlobals` with `RunWithVariants` to run the
scenario package's initializers and `init` functions in the model
before setup. Each schedule starts from that initialized state, including
aliases between globals. Changes made by the host test are invisible.
The model must support the whole package initialization. Imported
packages still follow the rules below. Native replay cannot isolate
these globals.

With a larger heap, a global array of scalar elements can exceed the
stack limit. Use a zero value or a leading literal with constant entries.
Indexing it works without copying the whole array. Copying it as a
value still has the usual size limit.

By default, a global initialized with a scalar constant or `make(chan T, n)` can
be read in a scenario. The capacity must be constant. An unconditional
`close` in a simple `init` is supported. The model creates a fresh
channel per search. A boolean, numeric or string global that no
initializer writes reads as its zero value. A function global can hold
a function assigned in `init` or passed from `init` to a one-argument
setter. The model does not execute arbitrary initialization code, so
it rejects a global that other initialization code writes, including a
helper called from `init` or the `init` of a package that imports the
global's package directly or through others. Each run starts from the
initialized value, so the model also rejects a global that any other
function in those packages writes or takes the address of, such as a
test that sets it before running the scenario or passes it to
`flag.IntVar`. Passing the address to a function that only reads through
it is fine. A method listed in `Replace` still runs its original code in
tests and initialization, so there a write in it rejects the global.
Writes from packages the model does not load, such as the external test
package of a scenario in an internal test, go unseen.
An error variable declared with `errors.New` keeps its identity. The
model rejects it when initialization code or a test changes it. For
another error that only needs identity comparisons, list its qualified
name in `ModelConfig.Sentinels`.
A sentinel declared with no initializer or initialized to nil stays
nil. A typed nil pointer in an error interface is a non-nil error.
If the model cannot tell whether a sentinel is nil, reading it fails as
a model limitation.
The model keeps only the identity of such an error. Comparing it and
`errors.Is` with it as the target work. If a type assertion, `errors.As`,
`errors.Unwrap` or an `Is` method depends on its value, the path fails as
a model limitation that names the variable.
A variable declared as a copy of another, as in `var ErrOther = ErrBusy`,
equals it. Two sentinels differ if both declarations call `errors.New`,
take the address of a new struct or give values of different types. If
the declarations do not tell whether two errors are equal, for example
because a function returns one of them, comparing them also fails as a
model limitation. This includes comparing an error with itself if the
model cannot rule out a panic or a NaN, even inside a struct or array.

The model rejects a global whose value comes from outside the Go source,
through `//go:embed`, `//go:linkname` or `-ldflags=-X`. Pass such a value
to the scenario with `schedtest.CompileCase` or replace the function that
reads it. The `schedtest` command passes the package patterns and names
set by `-X` to each test binary. Running `go test` directly leaves the
model only the last `-ldflags` argument in the build information, and
none with `-trimpath`. An earlier matching assignment can go unseen.
The binary also lacks the original build directory, so the model treats
relative package patterns as possible matches in that case.

A scenario can also write a global, such as a counter guarded by a
package-level mutex. The initial value must be the zero value of any
type, a scalar constant, an empty map literal or a channel as above.
Every run starts from that value. The model rejects the global when
initialization helpers write it, or when a `Test`, `Benchmark`, `Fuzz`
or `Example` function, or `main` in a program that go test did not
build, writes it outside a scenario, directly or through a helper,
because the scenario would then start from a value the model does not
know.

Passing a setup to `Compile` or `Check`, or storing it in a table, does
not by itself run it in the host. A call from test or initialization
code counts even when the helper takes a `*schedtest.Scenario`. When a
callback escapes to reflection or an indirect call has several possible
targets, the model checks each possible writer. Any other function
that initialization stores in a package variable counts as run outside
a scenario once a test or initialization reads the variable.

The same holds for the contents of a map or channel. Adding a registry
entry, sending or closing from such code rejects the global. So does
passing the map or channel on, except to a function in a loaded package
that only reads it. Methods that this code calls through an interface
count as well, also when a package variable holds the value. When a test
hands a value to a library that could call it, all methods of the value
count. Printing a value with `fmt`, `log` or `testing` counts only
`Error`, `Format`, `GoString` and `String`. The rejection names the
function that can change the global. A method
that only a library calls goes unseen when initialization code puts the
value in the interface and the test never reads it, as with a handler
in a package-level `http.Server`.

A retry counter can keep an otherwise identical spin loop from revisiting
the same state. Use `schedtest.ModelConfig{Yield: []string{"queue.backoff"}}` to
replace direct calls to that helper with a scheduling point. Arguments
are evaluated. The body is skipped. Use this only when the counter and
delay have no effect on the property under test.

## Checking operation order

Use [linear.Spec](linear.md) to generate calls. If the scenario makes
its own calls, [record their inputs and results](linear.md#checking-operation-order)
with `schedtest.CompileLinear`.

## Reductions

A [reduction](performance.md#reductions) skips orders that lead to
equivalent outcomes. Try it on a small case first and compare with
the default search.

### Indexed slices

If each actor owns one element of a slice, [declare the relationship](performance.md#indexed-slices)
so the search can recognize interchangeable actors.

## Speed and memory

See [tuning a compiled search](performance.md#speed-and-memory)
for build costs, benchmark setup, memory estimates and storage limits.

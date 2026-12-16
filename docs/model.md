# Test existing methods on the interpreted runner

The interpreted runner executes your package's Go code and copies the
program state at each scheduling point instead of starting goroutines.
Use it through `schedtest.Check` for small, bounded tests of
synchronized Go code. Put the test in the package that defines the
methods. Run it with `go test`. No annotations or generated files are
needed.

```go
package counter

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type counter struct {
	mu sync.Mutex
	n  int
}

func (c *counter) add() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
}

func TestCounter(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var c counter
		done := 0
		s.Group("add", 2, func(*schedtest.Actor) {
			c.add()
			done++
		})
		s.Invariant(func() bool { return c.n == done })
	}, schedtest.Options{})
}
```

The invariant runs after each step, and `done` counts the workers that
returned, so the check fails if an increment goes missing. A named setup
function also works. Check logs which runner it selects. A
[generated plan](schedgen.md) registered for the setup takes precedence.
To force the interpreted runner, call
`schedtest.ModelConfig{}.Check(t, setup, schedtest.Options{})`.
Allocate shared state in setup. Actors and callbacks can capture it.
Put each inline scenario on its own line. `schedtest.Both(t, setup)`
runs the same setup in `native` and
`interpreted` subtests. Compare outcomes across the two runners. Their
schedules have different steps.

Setup may capture a `*testing.T` for `Helper`, `Error`, `Errorf`, `Fatal`
and `Fatalf`. The interpreted runner stops at the first failure. Use integers,
strings or booleans in messages. For tests shared with the native
runner, use the [actor methods](goroutines.md).

## Scope

The interpreted runner supports the subset of Go below. Compilation
lists anything else with its source location and call path, so an
unsupported test fails before the search starts. [External
calls](#external-calls) shows how to replace a call the runner cannot
execute.

- Same-module functions and methods, closures, ordinary returns and
  defers, integer and string operations except slicing a string, structs, arrays, pointers and
  slices. Slice growth uses doubling or the requested size, whichever
  is larger. Avoid tests that depend on the allocator's choice of capacity.
- `sync.Mutex`, `sync.Cond` with a mutex, `sync.RWMutex` lock and unlock
  operations, `sync.Once.Do` and `sync.WaitGroup` Add, Done, Wait and Go.
  A `go` statement evaluates arguments in the parent and starts a
  separate actor. Set `ModelConfig.Goroutines` to bound concurrent
  children (eight by default). Returning frees a slot. Use a closure
  for builtins without direct support. Use wait groups according to the Go contract.
- Integer functions in `sync/atomic`, typed integers, `atomic.Bool`,
  `atomic.Value` and `atomic.Pointer[T]`. Operations in actors are sequentially consistent
  scheduling points. Setup and invariant reads run without yielding.
  The pointer functions support round trips through `unsafe.Pointer`
  for one concrete pointer type per scenario. Pointer arithmetic
  and integer casts of pointers are outside the model. Use concrete
  type assertions on values returned by `atomic.Value.Load`.
- `runtime.Gosched` yields to the scheduler. The integer functions in
  `math/bits` execute without yielding. `slices.Contains` accepts
  booleans, integers and strings.
- Buffered and unbuffered channels, close, comma-ok receives and select.
  Each ready case and unbuffered partner is a choice. Setup must not block.
- `context.Background`, `TODO`, `WithValue`, `WithoutCancel`, `WithCancel`,
  `WithTimeout`, `WithDeadline`, the corresponding cause constructors,
  `Cause`, `AfterFunc` and the resulting Value, Done, Deadline, Err and cancel calls.
- Same-module concrete methods called through nonempty interfaces.
  Maps with integer, string or boolean keys use sorted iteration. A range
  skips deleted keys and ignores later insertions. Other Go iteration
  orders are outside this model.
- `time.Now`, `time.Since`, `Time.Add`, `Time.Before`,
  `Time.IsZero`, `time.Sleep`, `time.AfterFunc`, `Timer.Stop` and
  `Timer.Reset`. Channels from After, NewTimer, Tick and NewTicker
  use logical time. Idle tickers skip ticks until a receiver waits
  or another deadline advances the clock.
- Compare errors with nil, package-level `errors.New` sentinels or
  `io.EOF`. Use `errors.New`, `Join`, `Unwrap`, `Is` and a single
  `%w` in `fmt.Errorf`. Custom matching is outside this subset.
  Keep invariants read-only. A panic ends the path.
- Four concurrent timer callbacks, a heap of 1,048,576 words and the
  same limit per actor stack. A path also has instruction and call
  depth limits. Exceeding a limit fails the search.

Arbitrary external calls, mutable globals and panic
recovery are outside this subset. Use the [native runner](goroutines.md)
to exercise runtime behavior. Keep ordinary Go tests alongside these
scenarios.

## Table tests

Pass other inputs explicitly. For example, vary the number of workers
without capturing the loop variable.

```go
for _, n := range []int{2, 3} {
    schedtest.CheckCase(t, n, func(s *schedtest.Scenario, workers int) {
        var c counter
        done := 0
        s.Group("add", workers, func(*schedtest.Actor) {
            c.add()
            done++
        })
        s.Invariant(func() bool { return c.n == done })
    }, schedtest.Options{})
}
```

Inputs can contain integers, booleans, strings, arrays and structs.
A pointer input copies its target into the model. If the pointer has an
`Invariant() bool` method, the model checks it after each step.
[See a struct example](../internal/modeltest/case_test.go). Use `schedtest.CompileCase`
for direct control over the search.

## What runs

The first test loads the active Go files with the Go toolchain and
type-checks imports from the same Go module. It converts each function
to SSA form when the scenario first reaches it. Keep the sources available when running
a test binary. The interpreter executes setup, then explores choices
from copies of the heap, actor stacks, timers and wait queues. Registers
and slices keep their values and aliases across a step. Each machine
retains its unique snapshots until the machine is collected.

An actor starts at its registration label. It runs until a lock attempt,
a condition wait, a signal choice, a channel operation, an atomic
operation, a sleep, an explicit `Step` or
`Choose`, or its return. Use `ModelConfig{SharedMemory: true}` to also stop before
ordinary loads and stores on the modeled heap. For example, two
increments can both read the old count before either writes. The
interpreter resolves aliases at each access and skips stack locals.
Escaped private data may add extra steps. Bulk operations, maps and
library intrinsics still run as units. This mode checks assertions
under sequentially consistent interleavings. Use `go test -race` as
well to detect data races.

A condition wait releases the mutex and must reacquire it after a wake.
Signal can select any current waiter. Broadcast wakes them all. The
clock can jump to the earliest pending deadline even while an actor can
run. An expired AfterFunc callback runs as a separate actor. Stop and
Reset report whether the timer was still pending. Reset can overlap a
previous invocation.

On failure, the replay shows call sites, named live scalar locals,
blocked calls and changes to setup fields. Changes to objects allocated
later can move in memory and are omitted from this field list.
Use [replay](replay.md) to reproduce a failure. For programmatic
searches, `schedtest.Compile(setup)` returns a `schedtest.Machine[schedtest.ModelState]`.
Its state IDs are local to that machine.

## External calls

Compilation lists unsupported operations with their source locations
and call paths. This session store formats IDs with `strconv.Itoa`,
which lives outside the module, so a plain `Check` fails with

```text
model: sessions_test.go:22: unsupported external call strconv.Itoa
        TestSessions$1 → TestSessions$1$1 → (*Sessions).New
```

To model a deterministic result, define a function in the test package
with the same signature and name it in `ModelConfig.Replace`.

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
	id := "s" + strconv.Itoa(s.next)
	s.ids[id] = true
	return id
}

// itoa stands in for strconv.Itoa. The scenario numbers at most nine
// sessions.
func itoa(n int) string {
	digits := [...]string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"}
	return digits[n]
}

func TestSessions(t *testing.T) {
	cfg := schedtest.ModelConfig{
		Replace: map[string]string{"strconv.Itoa": schedtest.Replacement(itoa)},
	}
	cfg.Check(t, func(s *schedtest.Scenario) {
		sessions := &Sessions{ids: map[string]bool{}}
		s.Group("login", 2, func(*schedtest.Actor) { sessions.New() })
		s.Invariant(func() bool { return len(sessions.ids) == sessions.next })
	}, schedtest.Options{})
}
```

The replacement applies only to this compilation. Check that the
substitute covers every input the scenario can reach. Unused entries
and signature mismatches fail compilation.

For a method, use `"import/path.Type.Method"` and give the replacement
the receiver as its first parameter. For methods in the scenario
package use the package name in place of its import path. Calls into
other modules require a replacement or a built-in model.

A global initialized with a scalar constant or `make(chan T, n)` can
be read in a scenario. The capacity must be constant. An unconditional
`close` in a simple `init` is supported. The model creates a fresh
channel per search. It does not execute arbitrary initialization code.
For an error that only needs identity comparisons, list its qualified
name in `Config.Sentinels`.

A retry counter can keep an otherwise identical spin loop from revisiting
the same state. Use `schedtest.ModelConfig{Yield: []string{"queue.backoff"}}` to
replace direct calls to that helper with a scheduling point. Arguments
are evaluated. The body is skipped. Use this only when the counter and
delay have no effect on the property under test.

## Checking operation order

Use [linear](linear.md) to generate calls from a script. For a custom
scenario, record the calls directly as shown below. The checker reuses
the sequential prefix of the previous history up to the first changed
or overlapping call. The full-copy runner checks from the beginning.

Use `schedtest.CompileLinear` to check a concurrent implementation
against a sequential one. For example, a counter whose `Add` returns the
new total should return 1 and 2 to two callers, even if the second
caller finishes first.

```go
package counter

import (
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// Counter is a running total that is safe for concurrent use.
type Counter struct{ total atomic.Int64 }

// Add adds delta and returns the new total.
func (c *Counter) Add(delta int64) int64 { return c.total.Add(delta) }

// addSequential is the specification: from a total, Add(delta) leads to
// total+delta and returns it.
func addSequential(total, delta int64) (next, result int64) {
	return total + delta, total + delta
}

func TestCounterLinearizable(t *testing.T) {
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, int64(0), addSequential,
		func(s *schedtest.Scenario, h *schedtest.History[int64, int64]) {
			var c Counter
			s.Group("add", 2, func(*schedtest.Actor) {
				call := h.Begin(1) // about to call Add(1)
				h.End(call, c.Add(1))
			})
		})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}
```

The history's two types are the input and the output of the call, here
the `delta` and the returned total.

Call `Begin` just before invoking the operation and `End` immediately
after it returns. At each completed execution the checker looks for a
sequential order that produces every recorded result. Overlapping calls
may occur in either order. If a call returned before another began, that
order must hold. The reference step must leave the input state unchanged.

Keep histories small. They are part of the state and can prevent merges.
The limit is 64 calls. Recorded values can contain integers, booleans,
strings, arrays and structs with exported fields. For an existing
history, call `schedtest.Linearize` directly.

See the [one-slot queue regression](../internal/modeltest/linear_test.go) for a
poll that misses a completed send and a [native replay](replay.md#native-comparison).

## Reductions

Start with the default search. For small finite examples,
`schedtest.Options{Verify: true}` compares the reached states or failure
with exhaustive execution.

- `schedtest.ReductionDynamicOrder` compares successors in both orders. It also
  works with timers. Every clock advance clears the sleep set.
- `schedtest.ReductionPartialOrder` infers which heap words and clock reads and
  writes each step makes. Probing can cost more than it saves. With
  `Symmetry` and [indexed slices](#indexed-slices) it needs cacheable
  steps, no tracing and an unlimited path count. [How the interpreted
  runner reorders steps](architecture.md#interpreted-reductions)
  describes the details.
- `schedtest.ReductionDPOR` uses [dynamic backtracking](search.md#equivalent-actors-and-independent-steps)
  including on timed models. A clock advance wakes all sleeping choices.
  Try it when actors update disjoint slots.
  A shared lock can make most steps dependent. The model tracks buffered channels, reader locks,
  wait groups and Once. Contexts and unbuffered handoffs still
  require conservative conflict checks.
- `Symmetry: true` is available for groups whose initial registers
  and continuations match. A live actor index distinguishes members.
  For workers with private columns or reader slots, see
  [indexed workers](search.md#indexed-workers).

### Indexed slices

For one producer followed by three interchangeable readers, declare
`schedtest.Lanes(s, 1, readers)` at the end of setup. Actor 1 owns
`readers[0]`. Repeat the declaration for each parallel slice.

If the readers run the same closure and directly index captured
slices with the same loop variable, use `schedtest.InferLanes(s, 1, 3)`
instead. It rejects computed indices and uses of the index outside
a subscript. Use `m.Explain(schedtest.Options{Symmetry: true})` to see
which captures and slices the model recognized.

Keep the index fixed. If it has a named type, reserve the type for
the actor's own ID. Other actors and checks must treat every permutation
of workers and their data identically. Inference checks how the workers
index the slices. It cannot prove that the entire program is symmetric.

Only declare `schedtest.Scratch(s, buf)` if every element is dead at every
scheduling point. The interpreter rejects reads before an overwrite in
the current step, including reads through aliases. Checks run at a step
boundary and cannot depend on scratch.

Run `Symmetry` with `Verify` on small inputs first. Verification
replays adjacent swaps on the full graph and uses those swaps to
compare reachable states independently of the sorted key.

## Speed and memory

Try `-compiled` when actors do a lot of arithmetic or slice indexing
between scheduling points. Compare the total time for the same search
with and without the flag, including the time to build the test overlay.

```sh
go install github.com/loov/schedtest/cmd/schedtest
time schedtest explore -run '^TestCounter$' .
time schedtest explore -compiled -run '^TestCounter$' .
```

The overlay compiles straight-line sequences of loads, stores, slice
indexing, integer arithmetic and comparisons. It leaves the package
files alone. Calls, branches and scheduling still use the interpreter.
Short searches can spend more time building the overlay than they save
during the search. Check `m.CompiledBlocks` to see how many blocks a
machine linked.

Use `schedtest.ModelConfig{Interpret: true}` to bypass both compiled
blocks and cached actor transitions, either to compare speed or when you
suspect either. In an indexed symmetry search, workers serialize access
to interned program data, so adding workers can slow it down. Pass a
callback in `Options.Storage` to see the bytes retained by interned
data, the visited index and cached transitions separately.

Use `m.StorageBytes()` for an estimate of the snapshot payload. In a
serial safety search, `schedtest.Options{MaxBytes: 64 << 20}` returns
`schedtest.ErrStorageLimit` and an incomplete result if the estimate
exceeds 64 MiB. The limit is checked at step boundaries. It excludes
compiler data, map overhead, spare capacity and search bookkeeping.
A process can use considerably more memory.

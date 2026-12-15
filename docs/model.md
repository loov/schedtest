# Explore methods on copied state

Use `github.com/loov/schedtest/model` for small, bounded tests of
synchronized Go code. Put the test in the package that defines the
methods. Run it with `go test`. No annotations or generated files are
needed.

```go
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
	model.Test(t, func(s *schedtest.Scenario) {
		var c counter
		s.Group("add", 2, func() { c.add() })
		s.Invariant(func() bool { return c.n <= 2 })
	})
}
```

Import `sync`, `testing`, `github.com/loov/schedtest` and
`github.com/loov/schedtest/model`. A named setup function also works.
Allocate shared state in setup. Actors and callbacks can capture it.
The setup function itself must have no captures. Put each inline
scenario on its own line. To exercise native Go too, pass the same
named setup to `schedtest.Test`. Compare outcomes across the two
runners. Their schedules have different steps.

## What runs

The first test loads the active Go files with the Go toolchain and
builds the package's SSA once. Keep the sources available when running
a test binary. The interpreter executes setup, then explores choices
from copies of the heap, actor stacks, timers and wait queues. Registers
and slices keep their values and aliases across a step. Each machine
retains its unique snapshots until the machine is collected.

An actor starts at its registration label. It runs until a lock attempt,
a condition wait, a signal choice, a sleep, an explicit `Step` or
`Choose`, or its return. Add explicit steps to expose interleavings
between ordinary reads and writes. The interpreter does not preempt
each memory access or detect data races.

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
searches, `model.Compile(setup)` returns a `schedtest.Machine[model.State]`.
Its state IDs are local to that machine.

## Reductions

Start with the default search. For small finite examples,
`schedtest.VerifyReductions()` compares the reached states or failure
with exhaustive execution.

- `schedtest.DynamicOrder` compares successors in both orders. It also
  works with timers. Every clock advance clears the sleep set.
- `schedtest.PartialOrder` uses inferred heap access sets on clock-free
  machines. The interpreter probes up to 16 variants per operation.
  Wider choices, allocations and condition operations conflict with
  everything. Probing can cost more than it saves.
- `schedtest.Symmetry` is available for groups whose initial registers
  and continuations match. A live actor index distinguishes members.
  A group of identical `func()` workers is a good starting point.

## State storage

The setup heap stays at fixed addresses. After an actor allocates,
the interpreter follows typed references from setup objects, stacks,
deferred calls and timers. It copies reachable dynamic objects in
reference order. An interior pointer keeps its offset. This makes
equivalent heaps compare equal across allocation orders.

A state key includes the heap root and each actor's live registers,
stack, pending calls and wait status. Changed pages update the path to
the root. Backtracking reuses the saved root. Interned pages, values and
snapshots remain in the machine until the search is discarded.

## Scope

- Same-package functions and methods, closures, ordinary returns and
  defers, integer and string operations, structs, arrays, pointers and
  slices. Slice growth uses doubling or the requested size, whichever
  is larger. Avoid tests that depend on the allocator's choice of capacity.
- `sync.Mutex`, `sync.Cond` with a mutex, `time.Now`, `time.Since`,
  `Time.IsZero`, `time.Sleep`, `time.AfterFunc`, `Timer.Stop` and
  `Timer.Reset`. The clock starts at a nonzero logical instant.
- Compare errors with nil, package-level `errors.New` sentinels or
  `io.EOF`. Keep invariants read-only. A panic ends the path.
- Four concurrent timer callbacks, a heap of 1,048,576 words and the
  same limit per actor stack. A path also has instruction and call
  depth limits. Exceeding a limit fails the search.

General interface dispatch, arbitrary external calls, mutable globals,
maps, channels, raw `go` statements and panic recovery are outside this
subset. Use the [native runner](goroutines.md) to exercise runtime
behavior. Keep ordinary Go tests alongside these scenarios.

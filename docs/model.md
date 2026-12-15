# Explore methods on copied state

Use `schedtest.Check` for small, bounded tests of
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
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var c counter
		s.Group("add", 2, func() { c.add() })
		s.Invariant(func() bool { return c.n <= 2 })
	})
}
```

Import `sync`, `testing` and `github.com/loov/schedtest`. A named setup
function also works. Check logs which runner it selects. A registered
[generated plan](schedgen.md) takes precedence. To force the source
runner, use `model.Test` from `github.com/loov/schedtest/model`.
Allocate shared state in setup. Actors and callbacks can capture it.
Put each inline scenario on its own line. Use `model.Both(t, setup)`
to run the same setup in `native` and `model` subtests. Compare outcomes
across the two runners. Their schedules have different steps.

Setup may capture a `*testing.T` for `Helper`, `Error`, `Errorf`, `Fatal`
and `Fatalf`. The interpreter stops at the first failure. Use integers,
strings or booleans in messages. For tests shared with the native
runner, use the [actor methods](goroutines.md).

## Table tests

Pass other inputs explicitly. For example, vary the number of workers
without capturing the loop variable.

```go
for _, n := range []int{2, 3} {
    model.TestCase(t, n, func(s *schedtest.Scenario, workers int) {
        var c counter
        s.Group("add", workers, func() { c.add() })
        s.Invariant(func() bool { return c.n <= workers })
    })
}
```

Inputs can contain integers, booleans, strings, arrays and structs.
A pointer input copies its target into the model. If the pointer has an
`Invariant() bool` method, the model checks it after each step.
[See a struct example](../model/case_test.go). Use `model.CompileCase`
for direct control over the search.

## What runs

The first test loads the active Go files with the Go toolchain and
builds the package's SSA once. Keep the sources available when running
a test binary. The interpreter executes setup, then explores choices
from copies of the heap, actor stacks, timers and wait queues. Registers
and slices keep their values and aliases across a step. Each machine
retains its unique snapshots until the machine is collected.

An actor starts at its registration label. It runs until a lock attempt,
a condition wait, a signal choice, a channel operation, a sleep,
an explicit `Step` or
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

## Compiled blocks

Run `go run github.com/loov/schedtest/cmd/schedtest explore -compiled .`
to compile straight-line sequences of loads, stores, integer arithmetic
and comparisons. The command builds a temporary test overlay. It leaves
the package files alone. Calls, branches and scheduling still use the
interpreter. Compilation adds startup time, so measure the full test
as well as the search. Use `m.CompiledBlocks` to see how many blocks a
machine linked. Set `model.Config{Interpret: true}` for a comparison.

## Reductions

Start with the default search. For small finite examples,
`schedtest.VerifyReductions()` compares the reached states or failure
with exhaustive execution.

- `schedtest.DynamicOrder` compares successors in both orders. It also
  works with timers. Every clock advance clears the sleep set.
- `schedtest.PartialOrder` uses inferred heap and clock access sets. The interpreter probes up to 16 variants per operation.
  Operations on the same condition share a waiter set. If a step can
  move heap addresses, the search compares both orders directly.
  Wider choices conflict with everything. Probing can cost more than
  it saves.
- `schedtest.DPOR` uses [dynamic backtracking](search.md#equivalent-actors-and-independent-steps)
  including on timed models. A clock advance wakes all sleeping choices.
  Try it when actors update disjoint slots.
  A shared lock can make most steps dependent.
- `schedtest.Symmetry` is available for groups whose initial registers
  and continuations match. A live actor index distinguishes members.
  Models using channels, contexts, reader locks, wait groups or Once
  conservatively treat all steps as dependent for access-based reductions.
  For workers with private columns or reader slots, see
  [indexed workers](search.md#indexed-workers).

### Indexed slices

When interchangeable actors capture a named integer ID, declare their
parallel slices at the end of setup. For example, with a producer and
three readers numbered from zero, use
`model.Lanes(s, 1, readers)`. Actor 1 owns readers[0].
Declare each parallel slice separately. The model pairs each slice
element with its actor's continuation and wait state at every step.
A serial symmetry walk keeps runnable snapshots along the current path
and stores a sorted key per visited state.

The model recognizes a captured index by its consecutive values.
Keep the index fixed and use its named type only for the actor's own ID. The program and its
checks must behave identically under every permutation of the declared
actors and elements. Avoid storing actor IDs or pointers into the
slices elsewhere. Only declare `model.Scratch(s, buf)` if every element
is dead at every scheduling point, including in checks and callbacks.
The search may clear this buffer between steps. A wrong declaration
can hide failures. Run `Symmetry` with `Verify` on small inputs first.

## Check the interpreter

`(model.Config{Compare: true}).Compile(setup)` checks each prefix
against a second run with a full heap and stack copy. It compares
readiness, frame positions, clock, failures and scalar setup fields.
`Reference: true` runs the full-copy version alone. It keeps dead
registers and unreachable objects and never merges prefixes. Use small
inputs or a path budget. The reference runner bypasses the optimized
register instructions. Both runners share the SSA front end and
synchronization rules.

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
Suspended actors share immutable frames. Each suspension point stores
one base register set. Sparse changes refer directly to that base.

Use `m.StorageBytes()` for an estimate of the snapshot payload. In a
serial safety search, `schedtest.Options{MaxBytes: 64 << 20}` returns
`schedtest.ErrStorageLimit` and an incomplete result if the estimate
exceeds 64 MiB. The limit is checked at step boundaries. It excludes
compiler data, map overhead, spare capacity and search bookkeeping.
A process can use considerably more memory.

## External calls

Compilation lists unsupported operations with their source locations
and call paths. To model a deterministic result, define a function in
the test package with the same signature and name it explicitly.

```go
cfg := model.Config{Replace: map[string]string{"strconv.Itoa": "fixedCode"}}
plan, err := cfg.Compile(setup)
```

The replacement applies only to this compilation. Check that the
substitute covers every input the scenario can reach. Unused entries
and signature mismatches fail compilation.

## Scope

- Same-package functions and methods, closures, ordinary returns and
  defers, integer and string operations, structs, arrays, pointers and
  slices. Slice growth uses doubling or the requested size, whichever
  is larger. Avoid tests that depend on the allocator's choice of capacity.
- `sync.Mutex`, `sync.Cond` with a mutex, `sync.RWMutex` lock and unlock
  operations, `sync.Once.Do` and `sync.WaitGroup` Add, Done and Wait.
  Register actors in setup. Use wait groups according to the Go contract.
- Buffered and unbuffered channels, close, comma-ok receives and select.
  Each ready case and unbuffered partner is a choice. Setup must not block.
- `context.Background`, `TODO`, `WithCancel`, `WithTimeout`, `WithDeadline`
  and the resulting Done, Deadline, Err and cancel operations.
- Same-package concrete methods called through nonempty interfaces.
  Maps with integer, string or boolean keys use sorted iteration. A range
  skips deleted keys and ignores later insertions. Other Go iteration
  orders are outside this model.
- `time.Now`, `time.Since`, `Time.Add`,
  `Time.IsZero`, `time.Sleep`, `time.AfterFunc`, `Timer.Stop` and
  `Timer.Reset`. The clock starts at a nonzero logical instant.
- Compare errors with nil, package-level `errors.New` sentinels or
  `io.EOF`. Keep invariants read-only. A panic ends the path.
- Four concurrent timer callbacks, a heap of 1,048,576 words and the
  same limit per actor stack. A path also has instruction and call
  depth limits. Exceeding a limit fails the search.

For maps, channels, contexts and boxed receivers, the model keeps heap
addresses stable. Unreachable allocations still count toward the heap
limit in these scenarios.

Arbitrary external calls, mutable globals, raw `go` statements and panic
recovery are outside this subset. Use the [native runner](goroutines.md)
to exercise runtime behavior. Keep ordinary Go tests alongside these
scenarios.

# Choose a search

For one search, call `Check` or `CheckCase` with `schedtest.Options{}`.
You can [limit the work](#limit-the-work) or [replay one schedule](replay.md).
To compare searches, compile the machine once inside [Run](compiled.md).

```go
m, err := schedtest.Compile(setup)
if err != nil {
	t.Fatal(err)
}
```

`m.Search(t, opts)` fails the test on the first error.
`m.Explore(opts)` returns the statistics and error to the caller.
The [native runner](goroutines.md) accepts the same options type but
rejects options that need a saved state, such as workers, reductions,
checkpoints and graphs.

[Compiled scenarios](model.md) and handwritten machines can
save a state and return to it later. This guide calls that a **value
search**. The [native runner](goroutines.md) starts each path from
scratch. It repeats earlier steps to reach the next choice, so its
step count can be higher. See [how the runners fit together](architecture.md)
for a comparison.

## Write a state machine

Use `machine.Machine` when you can describe the entire state as a
comparable Go value. In this example two actors each take one turn.
The search tries both orders and merges the identical final states.

```go
package turns

import (
	"testing"

	"github.com/loov/schedtest/machine"
)

func TestTurns(t *testing.T) {
	type State [2]bool
	m := machine.Machine[State]{
		Actors: 2,
		Offer: func(done State, actor int) (string, int) {
			if done[actor] {
				return "", 0
			}
			return "take turn", 1
		},
		Resume: func(done State, choice machine.Choice) State {
			done[choice.Actor] = true
			return done
		},
	}
	m.Search(t, machine.Options{})
}
```

`Offer` returns the step label and number of choices. Zero disables
the actor. `Resume` receives the chosen actor and variant and returns
the next state. Both functions must depend only on their arguments.
Use `Check` to validate each transition's result or `Terminal` to
inspect a state where no actor can run.

## Check scenario coverage

Use `Product` to enumerate inputs, then discard invalid combinations.
`Pairwise` selects a subset that retains every feasible pair of values.
Pass the valid cases or the subset to `CheckCases`, giving each a stable
subtest name. A pairwise run can miss a failure that takes three inputs
together. Keep that case as a separate regression.

Inside a compiled scenario, call
`s.Cover("last credit held", func() bool { return free == 0 && waiting })`
to require a state. The search checks setup and each scheduled step.
The predicate must only read state. A limited search also fails if it
misses a goal. A checkpoint saves the first witness for
each goal and defers the coverage check and callbacks until the final chunk.
Order reductions can skip intermediate states. If any goal remains
unreached at the end of such a search, it retries without the reduction
before reporting a miss. `OnCover` runs after the retry. Both attempts
share the path, time and storage budgets, and the returned counts include
both. If no paths or time are left for the retry, the error says that the
reduction can skip states. Use a serial search without symmetry or
compaction.
This differs from `Options.Coverage`, which orders choices by visit count.

Set `Options.OnCover` to receive each first witness and its reduced path.
Pass `Schedule(w.Reduced)` to `Options.Schedule` on the same scenario.
Replay reports the goals it reached and skips the requirement to reach
the others.

## Check a known fault

Run the unchanged case first. Then call `SourceMutation.Run` with a
function that uses the supplied `ModelConfig` to compile the scenario
and returns `m.Explore(opts)`. Use `cfg.CompileCase` for a fixed
input. Check the returned error before inspecting `result.Failure`.
A nil failure means the fault survived. Check its cause against the
expected property and record `result.Stats.Runs` and
`Schedule(result.Failure.Reproducer())` for replay with the edit applied.

Inside [a compiled test](compiled.md), call
`change.Config()` before the build. Check the error and pass the
returned configuration in the slice given to
`schedtest.RunWithVariants`. Call `change.Run(search)` inside the
callback. Both calls read the source, so changing the file between
them can select an undeclared variant.

A source mutation reads its file relative to the working directory.
It requires exactly one match. For larger edits, `ModelConfig.Overlay`
accepts replacement contents for existing source files. Relative overlay
keys start in the scenario package. Only the model sees the replacement
source. Native replay is unavailable for these
runs. The compiler can follow a named setup when it moves within
a file. See [source binding](compiled.md#declaring-source-variants)
for the restrictions on literals and edited declarations.

## Limit the work

To try just the first ten paths, pass `schedtest.Options{MaxRuns: 10}`
to `Check`. Inspect `stats.Complete` to see whether more paths remain.

For more control, this example tries schedules with increasingly many
preemptions and stops after a five-second budget.

```go
stats := m.Search(t, schedtest.Options{
	PreemptionBound: new(2),
	Iterative:       true,
	Coverage:        true,
	Seed:            42,
	TimeLimit:       5 * time.Second,
})
t.Log(stats.Complete)
```

A preemption switches away from an actor that could still run. Blocking
and completion allow a free switch. This example starts at zero
preemptions and tries up to two. Coverage tries less frequently visited
choices first. It counts by actor, label and variant, including the
source location when the machine provides one. A nonzero seed shuffles
which actor runs next and the individual outcomes of `Choose`, and breaks
coverage ties reproducibly. For choices with more than 64 variants, both
policies treat the choice as one entry and visit its variants in order.
For one pass, omit `Iterative`. A nil `PreemptionBound`
allows any number of preemptions. Use `new(0)` to allow none.

- Check `Stats.Complete`. A path or time budget can stop a successful
  test while choices remain. Replaying a single schedule also leaves
  `Complete` false.
- With a preemption bound, `Stats.BoundComplete` reports whether every
  path within the requested bound was checked. A run can finish that
  search while `Complete` stays false. If a budget interrupts it, both
  flags stay false.
- `Options.MaxRuns` limits paths. `MaxSteps` limits steps per path and
  defaults to 1000. Needing an extra step fails the test.
- `TimeLimit` sets the wall-clock budget. The value
  search checks between steps and the native runner between paths.
  Neither interrupts a running callback.
- `Options.Trace` receives each path. Iterative passes can repeat paths.
  `Stats.States` reports the largest count in any one pass. A pass that
  stops early can miss states from earlier passes while reaching new ones.

Return an error or panic to fail a search from a callback of a machine.
Do not call `t.FailNow`, `t.Fatal`, `t.SkipNow` or `runtime.Goexit` there.
They end the goroutine that called the search. With `Workers` above 1, the
search reports the exit as an error instead, even if it runs serially because
of `MaxRuns` or `GOMAXPROCS`. This applies to every callback of the machine
and the options, including `Eventually`, `Trace` and those that only the
report of a failure calls, such as `Site`. If the search has already found a
failure, it returns that one and notes the exit in the report.

Use serial searches without reductions for preemption bounds, ordering
policies and checkpoints. A time limit alone also works with serial
safety reductions, except `ReductionEntry` and partial order combined
with Symmetry.

## Resume a search

Keep one checkpoint for the life of a serial value search.

```go
cp := &schedtest.Checkpoint{ID: "counter-v1"}
opts := schedtest.Options{Checkpoint: cp, MaxRuns: 100, Seed: 42}
for !cp.Done() {
	stats, err := m.Explore(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(stats.Runs, stats.Steps, stats.States)
}
```

Runs and steps count work in this chunk. States accumulate across chunks.

Each chunk first replays the steps of the path where the last one stopped.
These count toward `TimeLimit` and `MaxBytes`, but not in `stats.Steps`. A
time limit shorter than this replay ends the chunk without a new step, and
a loop until `Done` never ends if every chunk does that. Allow time for at least
one full path, up to `MaxSteps` steps with their callbacks, or limit the
chunks with `MaxRuns`. If a chunk under a time limit reports zero steps and
`cp.Done()` is still false, raise the limit.

`Done` means the search exhausted its configured bounds. Under a
preemption bound a cheaper visit to the same state with the same last
actor leaves more preemptions available, so the search can reopen that
state.

Use `cp.MarshalBinary()` to save the pending branches and visited keys.
Restore trusted data with `cp.UnmarshalBinary(data)` on a fresh checkpoint
with the same ID. It returns an error if the data is damaged, or if a version
of schedtest with another format or search order saved it. Then start over
with a new checkpoint. Change the ID whenever the model or checks change.
Keep the search options that affect traversal the same between chunks.
You can change the time, path and storage budgets, the `ExpectedStates`
allocation hint and the `Trace`, `Storage` and `OnCover` callbacks.
Failed searches and iterative passes cannot resume. Omit the checkpoint
when replaying a schedule with `Options.Schedule` or `-schedtest.replay`.

For a [compiled scenario](model.md), keep the `Compiled` value returned by
`Compile` or `CompileCase` and resume it in the same process. Each machine
numbers its own states. For a table of inputs, keep one machine and one
checkpoint per input. The one-shot helpers `Check`, `CheckCase` and
`CheckCases` discard their machines and reject checkpoints.

## Speed up a value search

Start with `m.Search(t, schedtest.Options{Auto: true})`. The test log names
the selected mode. Call `m.Explain(opts)` to see the choice without
running the search. Explicit options take precedence.

| Option | When to try it |
| --- | --- |
| `Compact` | Each step changes only a small part of a large state. |
| `Symmetry` | Swapping actors preserves every check and outcome. |
| `Reduction: schedtest.ReductionPartialOrder` | The model declares which fields each step reads and writes. |
| `Reduction: schedtest.ReductionEntry` | Managed actors start by taking a mutex or making a choice. |
| `Reduction: schedtest.ReductionDPOR` | The machine can track guard reads and most actors touch separate data. |
| `Reduction: schedtest.ReductionDynamicOrder` | The model lacks access information and steps are cheap to repeat. |
| `Workers: 4` | Individual transitions are expensive and independent branches can run concurrently. |
| `ExpectedStates: n` | You can estimate the visited table size in advance. |

Auto weighs the state size, actor count and estimated share of fields
written per step. The generator counts possible writes at each scheduling
point, weighting groups by size. If a step needs a full scan, the estimate
counts every field. This hint affects performance only. Choosing a mode
never runs actors or probes their callbacks.

Small searches often finish before a journal pays for itself. Auto favors
copying for dense writes and partial order for sparse writes with known
dependencies. Larger reversible states favor Compact. These are estimates,
so benchmark explicit modes on your own model. Symmetry requires an explicit
request because a custom check can distinguish actors.

### Compact storage

Compact search updates one state in place and undoes writes when it
backtracks instead of copying the whole state at each branch.
Timers, locks and channels can require a scan of all shared fields.
[Compact storage](architecture.md#compact-storage) describes the
visited table.

Typed machines can inspect the current state by pointer for invariants,
deadlock checks, deadlines and actor selection. Assigning a new callback
to the machine overrides the generated one in copied and compact searches. For a
handwritten machine, `BindObservers` pairs existing callbacks with
read-only pointer versions. Never change the state or keep its address
after an observer returns.

Use one worker. You can combine Compact with Symmetry. On small inputs,
set `Audit: true` to check offered choices, transitions, incremental
hashes and rollback against copied states. For a handwritten journal,
call `Touch` on every changed index or leave the field for a full scan.
One `Touch` turns off the scan of that field for the step. A changed index
without its own call can then hide states, which only `Audit` reports.
To compare against a full scan, use `Compact: true, Rescan: true`.
This ignores index hints for this search only. The journal still uses
the declared write set to decide which arrays to scan.

### Equivalent actors and independent steps

Symmetry sorts a copy of each interchangeable group's frames and moves
condition waiter bits with them. Replay keeps the original actor numbers.
Check any application data containing actor IDs before enabling this.
First-fit allocation, fixed priorities and required participants can all
break symmetry. Changing the execution order does not change which index
gets the first available resource.

Set `Options.Reduction` to select an order reduction. For example,
`schedtest.Options{Reduction: schedtest.ReductionDPOR, Symmetry: true}`
combines backtracking with symmetry. The zero value leaves order
reduction off unless `Auto` selects it.

Order reductions require state merging and cannot run with Compact.
Except for `ReductionEntry`, they support at most 64 actors.
Symmetry also combines with Compact and
with partial order on the [compiled model with indexed
lanes](performance.md#indexed-slices), as long as the search is serial and has
no path limit, time limit, trace, graph or verification. Dynamic order runs
without Symmetry.

- Entry reduction runs independent actor starts first. For a typed
  snapshot the compiler proves which starts can move ahead. If the
  proof is missing or the machine has changed, search explores all
  orders. The managed model checks the words read by the starts after
  every step and restarts in full if any change. Use a serial search
  without a run limit, time budget, tracing, graph recording or symmetry.
  See the [lock groups test](../internal/compilertest/mutex/_layout/groups_test.go).
- Partial order uses access sets. A clock advance wakes every sleeping
  actor, so timed machines need no `ClockAccess`. Include every variant
  and every effect on readiness through the next scheduling point.
  Omitting a dependency can hide a failure. Use `Access{Unknown: true}`
  when unsure. The compiler can track up to 64 parts of a snapshot,
  including channels, wait sets and the clock. It can distinguish
  [independent rows](../internal/compilertest/lanes/peer_test.go)
  of an array. When it cannot isolate an indexed access, it counts
  the whole field or treats the access as unknown.
- Dynamic order runs the steps in both orders on copies. It checks that
  choices stay enabled and outcomes agree. Keep `Resume` free of side
  effects. A clock advance clears the sleep set. These extra calls
  take time but do not count toward Steps.
- DPOR starts with one actor. It records the reads and writes in the
  suffixes below that step. A conflict with another actor, a cycle or
  an unknown dependency causes it to backtrack and try the other
  enabled actors. DPOR accepts serial safety searches. On timed machines
  provide `ClockAccess` and count the clock toward the 64-actor limit.
  `Access` must include the reads of disabled actors' guards and any
  reads by the checks. Disjoint steps must preserve those dependencies.
  The compiled model supplies this information for its own checks.
  It tracks buffered channel readiness, queued writers and map keys.
  Different keys can share a dependency bit. A whole-map operation
  conflicts with every key. An unbuffered handoff can advance two
  actors, so DPOR treats it as a conflict.
  With `Symmetry`, DPOR merges canonical states. On a repeated visit
  it backtracks conservatively because actor numbers can change.

### Indexed workers

On the compiled model, [declare parallel slices](performance.md#indexed-slices)
to merge equivalent workers throughout the run.

Use `m = m.Interchangeable(first, count)` before enabling `Symmetry` if
permuting a contiguous group of actors **and their data** preserves
the protocol. Set `Offer` and `Unstarted` before the call. The search
tries first entries in registration order, skipping unstarted peers
that cannot run yet. All later choices stay available.
A priority reader, an index-dependent check or a callback that treats
one worker differently can invalidate the declaration.

If actor 0 produces work and actors 1 and 2 are equivalent consumers,
verify the swap on a small input.

```go
m = m.Interchangeable(1, 2)
m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
```

Verification follows each adjacent swap from the initial state and
checks the correspondence of reachable states, offers and deadlines.

### Parallel searches

Workers share visited states. Machine callbacks must tolerate concurrent
calls. Trace calls run serially, but path order and the first failure may
vary. A positive `MaxRuns` or an explicit schedule keeps the search serial.
The search runs at most `GOMAXPROCS` workers at once. `Explain` reports
the worker count it will use.

Measure the tradeoffs from the repository root.

```sh
go test ./internal/search -run '^$' -bench '^BenchmarkSearchModes$' -benchtime=100ms -benchmem
go test ./internal/search -run '^$' -bench '^BenchmarkTable$' -benchmem
go test ./examples/indexed -run '^$' -bench BenchmarkLatency -benchmem
go test ./examples/race -run '^$' -bench . -benchmem
```

The race and indexed examples use
[`RunBenchmark`](compiled.md#running-benchmarks).
The child measures each search after setup. The histogram's `copy`,
`rescan` and `indexed` cases use the same compiled machine.
All three check that the search visits 1,014 states.

## Check a reduction

On a small terminating model, run
`m.Search(t, schedtest.Options{Verify: true})`. This compares
the reached states and terminal states separately with exhaustive
execution. Request `ReductionDPOR` or `ReductionEntry` explicitly to
check those modes. Both skip intermediate states, so verification
compares only their terminal states.
For symmetry it compares canonical states. With `Lanes` it checks the
declared swaps on the ordinary search but does not run the lane walk
that a plain `Symmetry` search uses. If the baseline fails, the reduction
has to fail too. Its failure can be another bug, so verification always
replays the failing path without the reduction and rejects the reduction
unless the path fails in the same way. The baseline does not merge states,
so it can exceed `MaxSteps` where the reduction passes. Verification then
asks for a larger limit without blaming the reduction. It blames a cyclic
state space only when the baseline ran out of steps. Specify a reduction to check
just that mode.

Use deterministic callbacks and an unlimited serial search. For a manual
comparison, `Exhaustive: true` disables state merging.

## Check transitions

An invariant can check that a counter stays within bounds. A transition
check can also detect a jump that skips a value within those bounds.

```go
s.Transition(func() int { return published }, func(before, after int) bool {
	return after == before || after == before+1
})
```

Return a value that contains the data you need. A pointer to a mutable
object cannot preserve its earlier contents. Both callbacks must be
read-only. A step ends at a scheduling point, which may be inside the
method being tested. Native scenarios use their explicit steps.

On a value machine, `CheckTransition(before, choice, after)` also sees
which step ran. The search checks each edge before merging states.
Use copied states without order or symmetry reductions.

## Check progress

Register one `s.Eventually(func() bool { return delivered })` or set
`m.Eventually`. Every maximal path must satisfy the predicate initially
or after some step. The predicate must be read-only. Safety checks
continue after it becomes true. A `schedtest.ProgressError` reports a
terminal failure or the start of a repeating schedule in `CycleStart`.

With `WeakFair: true`, every continuously enabled actor must eventually
run. Clock advances count as an actor. To require a particular operation,
match its choices with `FairActions`. For example, an actor repeatedly
offers `a.Choose("send", 2)`. Variant zero waits and variant one sends.
Actor fairness alone permits the actor to wait forever.

```go
send := func(c schedtest.Choice) bool {
	return c.Label == "send" && c.Variant == 1
}
opts := schedtest.Options{FairActions: []schedtest.Action{send}}
```

Each action is enabled when at least one offered choice matches it.
`machine.Enabled(state, send)` tests this directly. A cycle that always
offers the send must take it. If the cycle sometimes disables the send,
the action imposes no obligation. A single step can satisfy multiple
actions. Set both options to require both actor and action fairness.

Fairness requires a finite value graph without reductions, path limits
or ordering policies. Serial searches check cycles during the safety
walk. Parallel searches check progress after the workers finish.
Native tests detect repeats along one path using a complete
`Scheduler.State` encoding and do not support fairness.

The [dining philosophers example](../examples/philosophers/README.md#starvation-leaves-one-person-waiting)
uses `Eventually` and `WeakFair` to find a cycle in which four actors
keep making progress and one waits forever.

## Check linearizability

Record invocation and return positions on one timeline. Here two calls
to the counter's `Add(1)` from [checking operation
order](linear.md#checking-operation-order) overlap. The second call
starts later but returns first, with the total 1.

```go
history := []schedtest.Operation[int64, int64]{
	{Start: 1, End: 4, Input: 1, Output: 2}, // Add(1) returned 2
	{Start: 2, End: 3, Input: 1, Output: 1}, // Add(1) returned 1
}
order, err := schedtest.Linearize(int64(0), history, addSequential)
```

The order `[]int{1, 0}` explains both results: the second call ran
first. Linearize accepts up to
64 completed calls. If no order works, it returns an error wrapping a
`schedtest.Violation("history is not linearizable")` that shows where
the longest order stopped.
The reference step must be deterministic and leave its input unchanged.
Use comparable state and outputs. Include the history in the search
state if a check depends on it.

### Recurring responses

Use `s.LeadsTo("close returns", closing, closed)` for a recurring
obligation on the compiled model. Each state where `closing()`
holds must satisfy `closed()` immediately or on every fair continuation.
For a value machine, append a named `Response` to `Machine.Responses`.
Each obligation checks all reachable triggers, including those after
a successful response. The extra passes reuse the machine's transitions.
Search statistics count the original graph walk.

Set `Options.Stutter` to allow waiting forever when no weakly fair
action is enabled. List mandatory actions in `FairActions`. For example,
an optional owner cancellation must not be the only way out of a wait.
With no fairness conditions every state may stutter.

### Finite protocols

For a finite protocol whose transitions form a directed acyclic graph,
use [protocol.Model](../protocol/protocol.go). Give it an initial state
and a deterministic function that lists each successor. Mark a step
required when a fair execution cannot stay forever at the current state
while that step is enabled. If all offers are optional the environment
may decline all of them. Set Terminal to reject unexpected deadlocks.

A progress condition with no trigger must hold at least once. A condition
with a trigger must hold at or after every state that satisfies the trigger.
The search propagates missing responses back through the graph and keeps
a replayable path on failure. Cycles and state limits fail the search.
Use Machine for protocols with retry loops.

For a reduction that keeps a prefix of the offers, call
`m.CheckReduction(state, reducedNext, nil)` from the full model's
`Observe` callback. It checks replay indices, the stutter rule and
both orders of each retained and omitted pair. For repeated action
names, pass a function that combines the two successors and rejects
conflicts. Check the full and reduced models separately for safety
and progress. Commuting steps can still hide an intermediate state.

`m.Witness(path, name)` confirms invariant violations, deadlocks and
pending responses where the environment can stutter forever. For these
failures, use `m.Shorten(path, name)` to remove unnecessary steps. For a
cycle or a state limit, use `m.Replay(path)` to inspect the final state
and rerun the search to check the failure.

Save a path with `protocol.Encode` and restore it with `m.Decode` on
the same configuration. The encoding stores positions in the offer
list, so a change in offer order can change the path.

For up to seven responses, `protocol.Explore64` stores a lossless 64-bit
key and the response bits in one word per occupied slot. A hash alone can
merge different states. Give each state a unique key. The key function
can reuse parts of the parent's key when those fields are unchanged.
Compare state and edge counts against `m.Explore()` on smaller cases.

Set `Every` to a number of completed states and `Report` to receive counts
and table size. With a `protocol.Checkpoint`, each interval rewrites all
completed subgraphs. At a fixed interval, the total bytes written grow
quadratically with the number of completed states. Increase `Every` for
large searches, or omit the checkpoint for frequent progress reports.

Rerunning the same search loads the checkpoint and revisits the
unfinished prefix. Change the checkpoint ID when the model,
properties or encoding change. Save and restore any key dictionaries
with `SaveKeys` and `LoadKeys`. Use a separate file for each search.

Use `Model.Cover` to require named predicates. Each `protocol.Goal` has a
`Name` and a read-only `Holds` function. The first path to each goal is
available in `Result.Covered`, including witnesses saved in a checkpoint.
`Observe` only visits states outside restored subgraphs.

[transport.Pipe](../transport/pipe.go) connects two actors through
bounded byte streams. A capacity of zero waits for the receiver. Use
CloseWrite to deliver EOF after buffered bytes, FailWrite to interrupt
a write after a byte count and SetDeadline to exercise timeouts.
A deadline reports os.ErrDeadlineExceeded. In compiled scenarios
deadlines use logical time.

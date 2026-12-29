# Research plan for one compiled SSA backend

Retire both `schedgen` and the interpreter. Compile ordinary Go scenarios
through one SSA backend that supports most of Go and matches the search
speed of today's [generated plans](schedgen.md). Users should be able to
run tests without generating or checking in files.

The interpreter defines ordinary and shared-memory scheduling during
migration. The [saved plan comparisons](compiled-overlay/baseline.md#unmatched-searches)
remain useful for performance and for understanding changed results.
New scenarios use the model's choices even when schedgen ordered
operations differently.

Start with the [implementation plan](compiled-overlay/implementation.md)
for the remaining features, work that can proceed in parallel and tests
for each milestone. This document describes the original experiments.

The compiler emits resumable Go for setup, actors, reachable helpers,
callbacks and checks. Generated code calls runtime functions for operations
such as parking on a channel, taking a snapshot or unwinding a panic.
The runtime owns scheduling and state. It never fetches the next SSA
instruction or dispatches register opcodes. Calls to native Go in the
comparison tests provide independent evidence of correctness.

The first experiments tested whole scenarios with both old backends
disabled and separated the speed of direct execution from the benefit
of small, typed snapshots. Keep the old implementations available
for comparisons during migration. The [retirement criteria](#5-retire-both-backends)
apply to the entire supported language subset.

Read the [experiment results](compiled-overlay/results.md) for the
measured storage and execution costs, Go corpus coverage and outstanding
retirement gates. The [publication study](compiled-overlay/publication.md)
checks shared array identity across collection and rollback. The
[pointer element study](compiled-overlay/edges.md) covers references
inside those arrays. The [graph study](compiled-overlay/graphs.md)
extends collection to recursive structs and cycles. The
[actor group study](compiled-overlay/groups.md) adds conditional
suspension and checks the channel scheduling differences. The
[channel study](compiled-overlay/channels.md) checks typed transfers
against the model at every prefix and replays failures in both
directions. The [mutex study](compiled-overlay/mutexes.md) matches
two search graphs to generated plans and measures the cost of copying
and rolling back their states. The [loop study](compiled-overlay/control.md)
checks back edges, arithmetic helpers and panic replay in typed snapshots.
The [method study](compiled-overlay/methods.md) checks shared struct
fields and lock lifetimes across nested calls that suspend.
The [call study](compiled-overlay/calls.md) follows bounded recursion,
closure captures and deferred results across pauses. It measures the
cost of reserving a separate field for every saved register.
The [setup study](compiled-overlay/setup.md) follows bounded branches
and loops and measures the cost of repeated actor registrations.
The [lane study](compiled-overlay/lanes.md) compares symmetry classes
and worker choices with both model modes and a generated plan.
The [row buffer comparison](compiled-overlay/results.md#row-buffer-scheduling)
accounts for the extra model steps around locks and broadcasts.

The [explicit test boundary](compiled-overlay/boundary.md) runs
selected tests in compiled children under ordinary `go test`. It
keeps setup, observers and repeated searches in one process.

## What runs today

On the research branch, [RunTest](compiled-overlay/boundary.md) uses
the [typed compiler](../internal/ssac/) in a child test executable.
[RunTestWithVariants](compiled-overlay/boundary.md#declaring-source-variants)
compiles declared source edits, replacements, rejections and yields
into the same child.
Outside that boundary, [Check](../check.go) still looks for a registered
plan before falling back to the model in an ordinary build. The
[CLI](../cmd/schedtest/run.go) delegates compilation to the same test
and benchmark callbacks as plain Go. Its overlay adds native gates to
the source files selected by the Go build.

### Earlier hybrid overlay

The [old overlay builder](../internal/compiler/legacy_overlay_test.go)
now runs only in compiler tests. It prepares the test sources and
gives the interpreter a view without the generated blocks.
[GenerateBlocksContext](../model_generate.go) visits reachable scenarios
and emits Go from [lowered SSA instructions](../model_fast.go).
[Binding](../model_blocks.go) matches the resulting code to each machine.

* Straight-line blocks cover runs of 2 to 64 eligible instructions.
* A function with a branch and at least four eligible instructions can
  use a region instead. Regions keep registers in Go locals and follow
  branches, parallel phi moves and loop back edges. An uncovered
  instruction returns control to [runFrames](../model_exec.go), which
  can resume generated code later in the same function.
* Calls, returns and modeled operations already have interpreter paths.
  Some have register instructions, so an exit can cost much less than
  a trip through the general SSA evaluator.

Reproduce the starting point from the repository root at `a7bcd584`.
The current CLI delegates compilation to `RunTest` and has no `-compiled` flag.

```sh
go run ./cmd/schedtest explore -compiled -run '^TestGenerated$' ./examples/race
```

At `a7bcd584` on linux/amd64 with Go 1.27.5, the package emitted four
blocks and the machine linked two. The generated plan and both model
runs visited 1,120 states in 2,804 steps. The [test](../examples/race/race_test.go)
checks those counts. Neither block count tells us how often the actor
ran generated code.

## 1. Compile one complete scenario

Start with `PageHits` in a fixture without its directive or generated
file. Use [scenario discovery](../model_compile.go) and [reachability
analysis](../model_analyze.go) to enumerate setup, the actor and the
invariant. Emit one Go function for each, with explicit continuations
at the two steps. Run it through the ordinary value search. Restore two
different values of `seen` at the same continuation and verify the
subsequent writes. Reproduce the lost update and replay its schedule.

For this test fail immediately on entry to `runFrames`,
`stepSSA` or a registered plan, including during setup and failure
reporting. Verify each guard by deliberately invoking the old path in
a separate test. Check the state and step counts above, terminal values
and visible traces. In a negative case omit a reachable helper from the
compiled output. Reject that scenario before searching, naming the
source location and call path. The other scenarios must still run.

### Get compiled code into the test

The CLI can generate a package overlay before building the test binary.
Plain `go test` reaches `Compile` inside an already built binary. An
overlay created then cannot add functions to that running executable.
Resolve this early with the same fixture.

* First build through the CLI. Cover named and inline setup, same-package
  and external tests, build tags and a table input passed at runtime.
* For plain `go test`, prototype running a compiled test in a child
  process. Check for duplicate setup effects, recursion, test selection,
  failure attribution and cancellation. Test a caller that keeps a
  `Machine`, installs a callback and resumes a search. Record which
  behaviors require in-process execution.
* If the child cannot preserve those semantics, evaluate a build-time
  wrapper and document the workflow change for a decision before
  migration. Keep the compiler and execution runtime identical across
  entry points. Never satisfy a missing build by interpreting the scenario.

Include source replacements and runtime configuration in this experiment.
Separate inputs that can be bound at runtime from changes that require
recompilation. Test two `ModelConfig.Overlay` replacements at the same
source position, changed imports, stale binaries and different build
flags. Each run must use the matching code or explain why it cannot run.

## 2. Match generated performance

Build a benchmark harness that stages the same package with
`BuildOverlay` and compiles a test binary with `go test -c` for each
variant. Preserve the source overlay for the model loader as
[the CLI does](../cmd/schedtest/run.go). Use `Compile` explicitly so a
registered plan cannot take over through `Check`.

| Comparison | What it measures |
| --- | --- |
| Candidate SSA backend against the saved plan for the same scenario | How far the search is from generated performance |
| Default model with and without `-compiled` on the same revision | Benefit of today's generated code with transition caching held constant |
| Current and candidate revisions, both with `-compiled` | Incremental benefit of one experiment |
| Current and candidate revisions, both without `-compiled` | Cost imposed on ordinary users |

Use `Interpret: true` as a correctness control. It also disables
[transition caching](../model_transition.go), so a timing against that
mode cannot isolate code generation.

Start with these workloads. Fix input sizes, search options and the
primary workload for each experiment before collecting timings.

| Workload | Question |
| --- | --- |
| [PageHits](../examples/race/race_test.go) | How much time does each short step spend executing, saving and restoring state? |
| [Latency](../examples/indexed/indexed_sched_test.go) | Can sparse writes to a large array match compact rollback? |
| [JobResult and Stream](../examples/selectcase/selectcase_sched_test.go) | What do select, queued delivery and unbuffered handoffs cost? |
| [Row buffer](../examples/rowbuffer/buffer_sched_test.go) | Can equivalent SSA actors match the generated methods under contention and cancellation? |
| [Transfer and SparseHeapWarm](../internal/modeltest/model_test.go) | How much time belongs to synchronization and snapshot storage? |
| A benchmark derived from [TestCompiledRegion](../cmd/schedtest/main_test.go) | How long do nested slice loops stay in generated code? |
| Matched loops with narrow integers, pointer-to-array indexing and a direct helper, varied one at a time | Which single operation breaks up a hot loop? |

In a diagnostic build, count executed instructions in blocks, regions,
register dispatch and `stepSSA`. Count entries, instructions per entry,
exits by opcode and source site, budget fallbacks, and steps served by
the transition cache. Preserve the original opcode before binding
replaces it. Separate generation, binding and execution counts. Check
the counters on a loop with a known trip count, a zero-trip loop and a
recovered panic. Keep counters out of timed builds.

Collect CPU and allocation profiles on the same searches. Attribute time
to generated code, dispatch, frame changes, heap access, snapshots and
search. Rank exits by their frequency and the measured cost of removing
one in a matched loop.

Produce a table for each workload showing the SSA
to plan time ratio where available, time and allocations per step,
retained bytes per state, the fraction of instructions compiled and
the top three reasons for returning to the interpreter. If the time
outside actor execution alone exceeds total plan time, compiling every
instruction would still miss the goal.

### Separate execution cost from state cost

Start with `PageHits`. Its [saved frame](../internal/ssac/testdata/baseline/race_plan.txt)
holds the program counter and the saved value of `seen`. Derive the
equivalent live values and shared fields from SSA. Try all four
combinations below with the same search and checks.

| Actor execution | Current snapshots | Specialized snapshots |
| --- | --- | --- |
| Current register dispatch and regions | Baseline | Isolate state cost |
| Generated code from one scheduling point to the next | Isolate execution cost | Measure the combined gain |

For the execution experiment, emit a resumable function that returns
to the executor at a scheduling point. Test a yield, restore and second
yield, including the path that restores a different saved value.
For the storage experiment, derive a fixed layout for proven bounded
state and copy only live values. Include enough information to resume
compiled code at every exit. Measure the conversion cost.
Then try a write journal on `Latency` and compare against both full
copies and the plan's [compact search](search.md#compact-storage).

Select a layout only when analysis proves its bounds and aliasing
rules. Emit calls to general heap operations for dynamic state. Test a
pointer that escapes through a closure and an allocation after a yield.
Neither may lose identity when restoring a branch. Derive access sets,
state equality and undo records from the same layout. Check them against
actual reads and writes before using them to skip schedules.

### Extend the hot paths

Use profiles to prioritize specializations. Every operation must also
work through the compiler's ordinary lowering when specialization is
unprofitable. Retest each change against the last accepted version.

1. **Keep a loop in a region.** Try `narrowInteger` first if arithmetic
   breaks up the loop. Reuse the interpreter's narrowing rules after
   every operation. Try `arrayAddress` separately if indexing dominates.
   The auxiliary field indexes a function-local shape table. Bind the
   actual length and stride safely or encode them in the key. Test two
   functions with identical operand indices and different array shapes.
2. **Reduce register traffic.** If entry and exit dominate, compare
   today's load and flush of region registers with loading only live
   inputs and storing only values needed at each exit. Exercise entry
   at every covered program counter, simultaneous phi swaps, a branch
   that skips a write and a panic recovered by a defer. Measure emitted
   source size and build time as well as saved loads and stores.
3. **Cross one direct call.** If call-heavy loops still dominate, try
   a statically resolved leaf with scalar inputs, one result and only
   proven non-suspending operations. Compare with the existing
   `callFunc` and `ret` paths. Charge the same call depth and instruction
   budget. Preserve the callee's fault location and caller continuation.
   Keep the general compiled call if inlining saves too little.

## 3. Cover ordinary Go

Expand from the first fixture in the following order. Require a working
program and a failing one at each stage, both with the old execution
paths disabled.

| Stage | Implementation question | Decisive test |
| --- | --- | --- |
| Control flow | Can direct Go branches and loop back edges preserve instruction limits and fault sites? | Recover a panic exactly at a budget boundary after a phi swap |
| Calls | Which locals survive a callee that suspends? | Recurse, block in a helper, restore and return multiple results through a defer |
| Dynamic targets | Can closures and interface values select compiled functions with the right environment and type arguments? | Switch concrete receivers on two branches and resume each after a yield |
| Dynamic data | Can compiled operations preserve heap identity across collection and rollback? | Keep aliases into overlapping slices, mutate a map and restore both branches |
| Concurrency | Can every modeled operation report its scheduling choices and dependencies? | Race select against cancellation, reacquire a lock and run a timer callback |
| Checks and diagnostics | Can replay reconstruct values and source locations from compiled frames? | Minimize a contract failure and distinguish same-text panics with different payload types |

Use the same continuation layout for calls, returns, deferred execution
and recovery. Compile indirect calls against a table of compiled targets
from the analysis. Reject an unresolved reachable call before search.
Use typed runtime helpers for modeled operations. A helper that reads
an instruction stream would reintroduce the interpreter.

### Measure Go coverage independently

Start from the [current language support](model.md#scope). Track
arithmetic and aggregates, pointers and allocation, slices and maps,
interfaces and generics, closures and defers, panic and recovery,
goroutines, channels, select, synchronization, timers and standard
library calls. Include programs that combine these features across
scheduling points. Keep external effects and runtime-specific behavior
visible as separate limitations.

Pin a Go revision and record the selected inputs and exclusions for
`TestGoCorpus`, `TestGoStdlib` and a set of real concurrent packages.
Extend the [Go test harnesses](architecture.md#checks-for-changes) to
run the same inputs through the overlay. For each family report native
passes, matching SSA results, rejections, model limits, skips and
disagreements. Count a pass only when the entire scenario ran through
the compiled backend. A skipped case provides no evidence of support.

Require every current passing case to keep passing. Review uncovered
families and add representative cases before claiming broad coverage.
Track workloads that use dynamic state even when no plan can serve as
a performance baseline.

### Prove that the same program ran

Before changing the emitter, add a test that compares results and checks
that the target operation ran in generated code. A silent fallback can
pass every result check. Keep a case that exercises general compiled
code and another that must produce a compile-time diagnostic.
Share one explicit list of supported operations between emission and
binding. Change the key version when its meaning changes and test
incompatible registrations.

* On small exhaustive searches compare choices, visible traces, terminal
  values, completion, failure type, panic payload type, source position
  and replay. Compare state and step counts between equivalent optimized
  runs. Replay a saved failing path in both directions.
* Extend [runner agreement](../internal/modeltest/agreement_test.go) with
  reproducible seeds. Use native Go and fixed plans where applicable.
  During migration run [ModelCompare](architecture.md#cross-check-the-interpreted-runner)
  separately from `Verify`. Capture observable results for live values
  and references that the full-copy comparison omits. Keep the seeds
  and expectations runnable after deleting both old backends.
* Vary `MaxInstructions` immediately before, at and after a fault, call,
  back edge and scheduling point. Check nil pointers, invalid indices,
  signed and unsigned wraparound, 32-bit widths and deferred recovery.
  Test aliases through helpers, closures and generic instantiations.
* Preserve access recording for reductions and replay history. Check a
  store followed by a read through an alias on the same heap page.
  Emit scheduling checks for `SharedMemory` at each eligible load and
  store. Compare choices and histories to the old shared-memory mode.
  Confirm that ordinary execution still uses the expected coarser steps.

Run the focused checks below, then the full suite, race tests and
[scheduler crosschecks](architecture.md#cross-check-the-search-modes).
Run the new differential cases through an actual compiled overlay too.
Ordinary `go test` alone does not generate those blocks.

```sh
go test -count=1 -run '^Test(BlockAfterFieldLoad|InstructionBudget|BranchBudget|CompiledPanicCount)$' .
go test -count=1 -run '^Test(CompiledOverlay|CompiledRegion|OverlayInterpreter)$' ./cmd/schedtest
go test -count=1 -run '^FuzzRunnerAgreement$' ./internal/modeltest
```

## 4. Evaluate optimizations

Run 20 alternating samples per version from separate checkouts on the
same idle machine. Record both revisions, Go version, architecture,
`GOMAXPROCS`, flags and input sizes. Use `benchstat` for search time,
bytes and allocations per operation. Keep profiling separate. For a
hot allocation or loop, inspect the generated test package with
`go test -c` and `-gcflags=-m=2` or `-gcflags=-d=ssa/check_bce/debug=1`.

Measure overlay generation, test build, model setup, first search and
repeated searches separately. Time the entire CLI invocation with cold
and warm Go build caches. Record generated bytes and binary size. For
repeated searches in one process, divide extra setup time by time saved
per search and round up. If the saving is zero or negative there is no
break-even count. Check that prediction against a timed batch.

Proposed acceptance criteria for a prototype are complete agreement,
at least 10% lower median search time on the chosen primary workload
with a significant `benchstat` result, and a net saving on a representative
end-to-end run or batch. Investigate any significant slowdown above 5%
on another workload or any new per-step allocation before proceeding.
Record inconclusive trials as such. Keep a short results table with
the profiles, measurements, break-even count and decision for each
candidate, including those dropped.

## 5. Retire both backends

The prototype thresholds measure progress. Retirement requires all of
the following.

1. **Match generated search time.** Freeze a baseline revision and
   fixtures for the first four workload groups above. Compare complete
   searches with equivalent choices, checks and reductions. Measure
   the best supported settings on both sides separately, including
   compact rollback. Explain differences in explored work before
   counting a speedup. Target an SSA to plan time ratio of 1.0 or less
   on each workload. As a proposed noise tolerance, require the upper
   95% confidence bound on the paired median ratio to be at most 1.05.
   Estimate it by resampling whole pairs. A nonsignificant difference
   alone leaves parity unproven. Report cold build and first-run costs
   alongside search time.
2. **Preserve behavior and expand coverage.** Publish the coverage table
   and resolve disagreements. Exercise plain `go test` and the overlay
   on the same source. Check choice numbering, failure reports, saved
   schedules, minimization, contracts and reductions. Identify any
   incompatible replay or checkpoint formats explicitly.
3. **Migrate the users of generated code.** Port each example and fixture
   to ordinary scenario setup, actors and checks. Cover custom plan
   initializers and observers, queued channels, atomic methods and timed
   starts. Provide replacements for [state encoders](schedgen.md#state-encoders)
   and [native wrappers](schedgen.md#wrap-a-native-method). Test the CLI
   and plain Go workflows with saved generated files absent.
4. **Migrate interpreter callers.** Exercise `Compile`, `CompileCase`,
   `CompileLinear`, scripts, replacements, source overlays and
   shared-memory scheduling through the compiler. Decide how to migrate
   `Interpret`, `ModelReference`, `ModelCompare` and the `-compiled`
   flag. Document API and build changes before removing compatibility
   code. Retain the old revisions in separate checkouts for comparisons.
5. **Delete both execution paths.** Run the suite in a build that
   excludes plan registration, the register dispatch loop and the SSA
   evaluator. Replace tests that require either backend with native
   comparisons, recorded regression cases and independent search checks.
   Remove the separate plan compiler, `schedgen`, its checked-in outputs
   and the interpreter. Keep SSA analysis, the compiled overlay and the
   runtime used by emitted code. Repeat the coverage and performance
   comparisons from a clean checkout after deletion.

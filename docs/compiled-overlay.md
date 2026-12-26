# Research plan for the SSA compiled overlay

Which parts of an actor are worth compiling into Go between scheduling
points? Start by measuring where generated code returns to the interpreter
and how much search time those returns cost. Use that evidence to pick
one small extension before trying to compile a whole actor.

The goal is a shorter time to the same search result, including the cost
of building the overlay. Keep `-compiled` opt-in during the experiments.
Keep one implementation of scheduling, snapshots, synchronization,
contracts and panic unwinding. The [fixed-layout generator](schedgen.md)
provides a useful comparison on scenarios both runners support.

## What runs today

[BuildOverlay](../internal/compiler/overlay.go) prepares the test sources
and gives the interpreter a view without the generated blocks.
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

Reproduce the starting point from the repository root.

```sh
go run ./cmd/schedtest explore -compiled -run '^TestGenerated$' ./examples/race
```

At `a7bcd584` on linux/amd64 with Go 1.27.5, the package emitted four
blocks and the machine linked two. The generated plan and both model
runs visited 1,120 states in 2,804 steps. The [test](../examples/race/race_test.go)
checks those counts. Neither block count tells us how often the actor
ran generated code.

## 1. Locate the cost

Build a benchmark harness that stages the same package with
`BuildOverlay` and compiles a test binary with `go test -c` for each
variant. Preserve the source overlay for the model loader as
[the CLI does](../cmd/schedtest/run.go). Use `Compile` explicitly so a
registered plan cannot take over through `Check`.

| Comparison | What it measures |
| --- | --- |
| Default model with and without `-compiled` on the same revision | Benefit of today's generated code with transition caching held constant |
| Current and candidate revisions, both with `-compiled` | Incremental benefit of one experiment |
| Current and candidate revisions, both without `-compiled` | Cost imposed on ordinary users |

Use `Interpret: true` as a correctness control. It also disables
[transition caching](../model_transition.go), so a timing against that
mode cannot isolate code generation.

Start with four workload groups. Fix input sizes, search options and the
primary workload for each experiment before collecting timings.

| Workload | Question |
| --- | --- |
| [PageHits](../examples/race/race_test.go), timed through the model | How much can we save in short steps? |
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

The first deliverable is a table for each workload showing the fraction
of instructions compiled, the top three reasons for leaving generated
code, and the share of search time spent in the affected functions.
If those functions account for less time than the target saving, even
eliminating their cost would fall short. Investigate the dominant cost
before adding opcodes.

## 2. Try one extension at a time

Pick the first experiment from the profile. These are independent
hypotheses. Retest each against the last accepted version.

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
   Leave recursion, dynamic dispatch, defers and uncertain callees to
   the interpreter. Stop if preserving frames costs as much as dispatch.

Only investigate a resumable actor function if profiles still show
frequent, expensive exits after these trials. Have it return to the
existing executor at each scheduling operation with a complete frame.
Test a yield, restore and second yield before extending its coverage.

## 3. Prove that the same program ran

Before changing the emitter, add a test that compares results and checks
that the target operation ran in generated code. On the baseline the
execution check should fail while the results agree. A silent fallback
can pass every result check. Keep a second case that must fall back.
Share one explicit list of supported operations between emission and
binding. Change the key version when its meaning changes and test
incompatible registrations.

* On small exhaustive searches compare choices, visible traces, terminal
  values, completion, failure type, panic payload type, source position
  and replay. Compare state and step counts between equivalent optimized
  runs. Replay a saved failing path in both directions.
* Extend [runner agreement](../internal/modeltest/agreement_test.go) with
  reproducible seeds. Use native Go and fixed plans where applicable.
  Use [ModelCompare](architecture.md#cross-check-the-interpreted-runner)
  separately from `Verify`. Add observable checks for live registers and
  referenced values that the full-copy comparison omits.
* Vary `MaxInstructions` immediately before, at and after a fault, call,
  back edge and scheduling point. Check nil pointers, invalid indices,
  signed and unsigned wraparound, 32-bit widths and deferred recovery.
  Test aliases through helpers, closures and generic instantiations.
* Preserve access recording for reductions and replay history. Check a
  store followed by a read through an alias on the same heap page.
  Keep `SharedMemory` on its current SSA path so every scheduled access
  remains visible. Check that interpreter source replacements through
  `ModelConfig.Overlay` still bypass compiled code.

Run the focused checks below, then the full suite, race tests and
[scheduler crosschecks](architecture.md#cross-check-the-search-modes).
Run the new differential cases through an actual compiled overlay too.
Ordinary `go test` alone does not generate those blocks.

```sh
go test -count=1 -run '^Test(BlockAfterFieldLoad|InstructionBudget|BranchBudget|CompiledPanicCount)$' .
go test -count=1 -run '^Test(CompiledOverlay|CompiledRegion|OverlayInterpreter)$' ./cmd/schedtest
go test -count=1 -run '^FuzzRunnerAgreement$' ./internal/modeltest
```

## 4. Decide whether to keep the change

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

# Implementation plan for one compiled SSA backend

This is the implementation record for the [original research plan](../compiled-overlay.md).
The [release checklist](#release-checklist) records the outcome.
Earlier sections include intermediate limits and work that was still
pending at each revision. For current instructions, see
[compiled tests](boundary.md), [migration](../schedgen.md) and
[verification](#verification-during-implementation).

**The compiler now has a general path and a fixed-layout specialization.**
[Managed frames](boundary.md#which-compiled-code-runs) cover 1,012 ordinary
and 169 two-parameter setups in the source survey. The survey builds
the union of their operations in one binary. The earlier surveys built
[248 ordinary setups](results.md#how-many-setups-can-use-typed-snapshots)
and [23 case setups](results.md#how-many-setups-with-inputs-can-compile)
with fixed layouts alone. See the [separate compilation and execution
counts](results.md#managed-frame-coverage) before comparing these numbers.
The final package audit passed 185 selections with both legacy runners
disabled. The [split audit](results.md#declaring-the-variants-used-by-a-test)
covers 771 model tests and seven fuzz targets across the ordinary and
variant builds. A separate binary runs 28 tests with managed frames
alone, including all 46 litmus cases.

The [selectcase example](../../examples/selectcase/selectcase_test.go)
runs through `Run` without a generated plan. Its three channel
scenarios preserve the choice order of the former interpreter.

A compiled helper can recover and return a named boolean or expose a
[recovered scalar](calls.md#reading-a-recovered-value) to its caller.
The [original recovery tests](../../internal/modeltest/recover_test.go)
run on compiled scenarios. A callback
can release its mutex while panicking, a deferred lock can block
before recovery and a later bounds error in the caller still escapes.
[Runtime fault tests](calls.md#runtime-faults-and-recovery) also
exercise suspended cleanup and a second panic in an actor defer.
The same package binary handles optimized, full-copy and
[comparison searches](boundary.md#comparison-mode).
Comparison checks tracked mutations and rollback against the full
copy. Both paths use the same generated actor code.

The [caller frame study](calls.md#bounded-tree-analysis) visits three
helper bodies for a depth-ten binary tree. The expansion budget still
charges all 2,047 invocations. The [fixed compiler](calls.md#compiler-cost-by-depth)
took 345 µs at depth ten, down from 42.7 ms. Only three of nine
[full searches](calls.md#full-search-costs) were faster with frames.
A depth-six tree uses six stack entries
for 64 leaves. Packing the return addresses reduced its amd64 snapshot
from 144 to 96 bytes. The [package test](../../compiled_frame_boundary_test.go)
checks both layouts together. Ordinary `go test` keeps inlining.
It can run actor-local closures over slice views, compile helper
assertions and [replay explicit schedules](boundary.md#native-replay)
including a constant actor panic with both old runners disabled.
Keep the small typed machines fast while removing the requirement that
the compiler know every actor, allocation and call frame in advance.

The [research plan](../compiled-overlay.md) describes the experiments.
This is the proposed build order after [the measurements](results.md).
It covers scenarios and modeled Go code. The scheduler, value search,
handwritten machines and native Go comparisons remain useful after
`schedgen` and the interpreter are gone.

See the status of the [four parallel changes](#first-four-changes). The
[implementation order](#implementation-order) shows which features can
proceed independently. The [performance comparisons](#performance-and-build-cost)
and [release checklist](#release-checklist) govern removal of the old code.

## Starting point

[`Run`](boundary.md) supports `Check`, `Compile`, `CompileLinear`
and their case variants on named setups and literals in the test
package and [same-module source dependencies](../../boundary_cache_test.go). `ModelOptimized`,
`ModelReference`, `ModelCompare`, [shared memory](boundary.md#shared-memory),
pool reuse and runtime budgets can be selected in the callback.
Declare source edits, package initialization, pool factories, sentinel
errors and call controls with [RunWithVariants](boundary.md#declaring-source-variants).

The [mixed-layout audit](results.md#what-still-differs) now covers the
16 tests that previously passed only with managed frames. Keep checking
the unmodified model tests against both layouts, including case inputs,
replay and edited compact observers. The [guarded corpus
runs](results.md#coverage-and-integration) now cover the Go drivers
and two x/sync packages. The
[paired warm searches](results.md#binding-deferred-arguments-and-return-pairs)
match the default model at 19 allocations and 3,572 bytes per search.
Warm Transfer, both SparseHeap searches and CompileSentinel met both
timing targets in two series. Warm Transfer was effectively tied
with the interpreter in the confirmation. All four
[first row-buffer searches](results.md#paged-snapshots-on-the-first-search)
now beat the default model, including storage reports and checkpoints.
[Indexing setup positions](results.md#managed-calls-and-branches)
cut 72% from fresh SparseHeap searches with the package already loaded.
The [row-buffer build study](results.md#building-the-row-buffer-tests)
measures first use separately. Filtering imported helpers reduced
the median command time from 1,041 to 557 ms on a child cache miss
with the Go build cache populated.

The baseline below is `bc282780` on `research/compiled-ssa`. The
[first parallel changes](#first-four-changes) raised ordinary builds
from 178 to [180](results.md#how-many-setups-can-use-typed-snapshots)
and guarded test executions from 11 to [90](boundary-history.md#package-coverage).
All 18 case-input builds still pass. Repeating the emission phase
from `2a28fdf1` through `1a3253c7` gave the same result at each of
the 1,124 ordinary sites and 173 case sites. Helper recovery then
added three ordinary setups, bringing the totals to 183 ordinary
builds, 18 case builds and 93 guarded test invocations. The
[frame fixtures](calls.md#runtime-faults-and-recovery) exercise
additional scenarios outside those surveys.
The surveys used Go 1.27.5 on linux/amd64. Keep the two populations
separate and compare individual cases when the corpus changes.

| Survey | Selected | Passed default analysis | Built | Rejected after analysis |
| --- | ---: | ---: | ---: | ---: |
| [Single scenario parameter](results.md#how-many-setups-can-use-typed-snapshots) | 1,124 | 997 | 178 | 819 |
| [Case input](results.md#how-many-setups-with-inputs-can-compile) | 173 | 168 | 18 | 150 |

The 127 and 5 sites outside default analysis also need classification.
Some require a different configuration. Some deliberately test errors.
The [package study](../../compiled_package_test.go) has a different
selection. It registered 1,315 sites including diagnostics and ran 11
original tests with traps at plan lookup and both interpreter entry
points. Its binary was 134,181,649 bytes. A registration, a successful
build and a passing test answer three different questions.

First diagnostics from [the surveys](../../compiled_coverage_test.go)
help identify work that several tests share.

| First obstacle | Single | Case | What to investigate |
| --- | ---: | ---: | --- |
| Unsupported closure cell | 57 | 3 | Captures that must survive a call, yield or branch restore |
| Unsupported call | 47 | 4 | Split by resolved callee and distinguish modeled operations from indirect calls |
| Restricted defer forms | 28 | 0 | A common unwind path for normal returns, faults and recovery |
| Escaping callback index or slice | 28 | 0 | 27 are in `TestLanesIndexUses`. Separate invalid symmetry claims from missing execution support |
| Shared `context.Context` | 21 | 5 | Context identity, cancellation and pending work |
| Case type requires a local struct without contracts | — | 30 | Separate history parameters, implicit checks and input representation |
| Shared pair of timer channels | 0 | 16 | 15 are in the timer order suite. One model must handle reset, reuse and dispatch |

These are selected buckets. A site can expose another obstacle after
its first one is fixed. Never waive a safety check to increase a count.

## Engineering decisions

* **One compiler owns execution.** Extend [`internal/ssac`](../../internal/ssac/)
  from the existing typed emitter. Share one description of operations,
  continuations, source positions and effects between setup, actors,
  callbacks and checks. Specialize proven bounded values into Go fields.
  Represent other values by references into snapshot storage. Both can
  occur in the same machine. A failed specialization must still use
  compiled code or report an unsupported operation at its source.
* **Keep scheduling and storage separate.** Generated Go chooses the
  next continuation. Runtime helpers implement operations such as
  parking, collection and unwinding. The runtime can select a compiled
  function by ID. It must never fetch and interpret the next operation.
  Use [the general experiment](../../compiled_workflows_test.go) for test
  cases and semantics only. It extracts interpreter bodies and its
  [seven general searches](results.md#general-storage) regressed by 26–91%.
* **Keep the explicit test boundary.** `st.Run` encloses the
  selected test, its setup, callbacks and searches. Reuse one compiled
  package per compatible build. A table row supplies data. Changing a
  case value or search option should not compile another executable.
  A child cannot return a live machine or Go closure to its parent.
  Migrate callers that need those objects together, inside the boundary.
* **Use model scheduling.** Preserve the interpreter's ordinary and
  `SharedMemory` choices independently. Retire schedgen scheduling
  with its plans. There is no legacy mode or automatic step translation.
  [Saved failures](../replay.md#saved-schedule-compatibility) record
  which scheduling rules produced their choices. Re-record plan failures
  against the model. Never remove an interleaving to win a timing.

## First four changes

| Work | Landed | Next check |
| --- | --- | --- |
| [Inventory](../../compiled_inventory_test.go) | Per-site JSON, 146 guarded invocations and 25 reference runs, including lost updates | Exercise shared memory with synchronization in case inputs |
| [Calls](calls.md#explicit-caller-frames) | Recovered scalars, nil interfaces, checked recovery and conditional actor cleanup | Support repeated registrations and reading runtime error values |
| [Scripts](boundary.md#progress-coverage-and-scripts) | Dynamic choice tables, replay and checks on executed predicate operations | Compile TestNamedScript with input-dependent actor registration, spawn and timers |
| [Search comparisons](baseline.md) | Matched PageHits and Latency graphs, terminal outcomes and replay differences for channels and the row buffer | Time equivalent searches on an idle machine and report different workloads separately |

The inventory and continuation work meet in A. The following checks
describe the intended scope of each change.

1. **Track runnable tests.** Extend `compiled_coverage_test.go` and
   `compiled_package_test.go` with a machine-readable result per source
   site and test invocation. Capture package, declaration, position,
   configuration, input or seed, outcome and the first unsupported
   operation. Use resolved objects within a build and explicit fixture
   IDs across revisions. Preserve analysis failures and distinguish
   expected rejection, expected violation, model limit, skip, build
   failure, mismatch and pass. Require the selected test to execute.
   Start with the eleven guarded tests, a deliberate rejection, a missing
   test and a planted wrong answer. Compare against the previous inventory
   so a newly compiling setup cannot hide a lost one.
2. **Prove a common continuation.** In [the compiler](../../internal/ssac/fixed.go)
   and [call expansion](../../internal/ssac/calls.go), lower one direct
   helper through an explicit frame as well as today's inline form.
   Have a test-only switch force either form. Resume at the same PC
   with two different caller values and compare every successor, including
   return, branch merge and panic site. Keep `PageHits` and `Latency` as
   controls. Do this before generalizing all calls.
3. **Complete one user-visible script feature.** Bind `ChooseNamed`
   with immutable literal choices first. Expose the option table at the
   suspended call to [scripts](../../script.go) and replay. Preserve
   numeric variants. Test duplicate and missing options, a label shared
   with actor entry and a helper that suspends. Run `TestAmbiguousNames`
   and all three rows of `TestScriptEntryLabel`. Preserve the separate
   model comparison for errors in the generated actor code.
4. **Freeze the migration benchmarks.** Record the plan and model
   revisions, inputs, flags, callbacks, traces, failure witnesses and
   machine sizes for all four [performance groups](#performance-and-build-cost).
   Save the first differing prefix of the channel and row-buffer graphs.
   Measure the current package build and repeated `go test` use before
   adding more generated code. Keep timings off machines running the
   comparison suites concurrently.

## Implementation order

| Milestone | Can start after | Evidence needed to close it |
| --- | --- | --- |
| A. Calls and storage | First changes 1 and 2 | Mixed fixed and dynamic state restores correctly under a guarded `go test` |
| B. Go operations | A for escaping values, immediately for local operations | The dynamic language fixture passes through the production compiler |
| C. Configuration and setup | Immediately for binding, A for dynamic registration | One test binary handles multiple cases, configurations and fresh globals without stale bindings |
| D. Scheduling | Immediately for fixed operations, A–C for dynamic ones | All example gaps and the randomized synchronization programs have matching outcomes |
| E. Checks and replay | Immediately for existing shapes, then B–D | Original failures, minimized paths, histories and corrections agree |
| F. Tools and migration | Immediately for build measurements, then C–E | Both entry points pass without checked-in plans or interpreter execution |

### A. Calls and storage

1. **Describe each suspension once.** Record live inputs and outputs,
   parallel phi moves, the next PC, fault site, read and write locations,
   heap roots and instruction charges. Include the caller's pending
   operands when a callee parks. Keep operand ordering from
   [`fixedOperands`](../../boundary_build.go). Compare charges immediately
   below, at and above each call, branch, fault and yield limit.
2. **Add resumable frames.** Save return destinations, receiver,
   environment and pending defers. Test recursion, multiple results and a
   deferred operation that blocks using the [frame fixtures](../../internal/ssac/testdata/dynamic/frames_test.go).
   Keep the inline path for proven small calls. Exceeding call depth or
   the instruction budget must produce the existing limitation.

   The [caller tests](../../compiled_stack_callers_test.go) now cover
   different depths, distinct return stores, their access masks and
   a caller that owns the last reference to an array. The [tuple
   tests](../../compiled_stack_tuple_test.go) vary which results survive
   at each destination. The [tree tests](../../compiled_stack_tree_test.go)
   check both return sites, popped slots and the last reference to an
   array across the second call. The [measurements](calls.md#frame-transition-costs)
   compare identical graphs before timing.

   The [bounded analysis](calls.md#bounded-tree-analysis) retains
   enough levels to track each pause through silent returns and
   each element pointer through recursive calls. The [limit checks](../../compiled_depth_limits_test.go)
   cover both a branching leaf and multiple recursive edges. The
   [package test](../../compiled_frame_boundary_test.go) registers
   fifteen explicit setups and one inline control together.

   The [defer tests](calls.md#suspending-result-defers) cover
   recursive tuple adjustments, a movable address kept across a
   child's pause, and a receive on the return and explicit panic
   paths. The two writers explore 252 ordinary schedules. Under
   shared memory scheduling, explore the full graph with state
   merging and verify the suffix after both writers have returned
   from the helper.

   [Runtime faults](calls.md#runtime-faults-and-recovery) now take
   the same cleanup path as an explicit panic. Replay checks the
   failing schedules in all three modes. The recovery test checks
   that a deferred atomic store runs even after the actor recovers.
   The helper `safely` in [TestRecover](../../internal/modeltest/recover_test.go)
   now reports a panicking callback to its caller. Both compiled
   layouts handle nested recovery and a deferred mutex acquisition
   on either side of recovery. [Panic replacement](control.md#panic-replay)
   covers a deferred scalar constant in actors and selected helpers.
   `TestRecoverValue` and `TestRecoverRepanic` check a recovered
   payload across a closure boundary, including replacement before
   a deferred lock can block. The [payload tests](../../compiled_payload_test.go)
   check type identity, zero values and a nil interface. An actor can
   keep distinct defer stacks on the way to its final pause. Repeated
   registrations, general conditional stacks and access to recovered
   error values still need support.
3. **Add snapshot-owned storage.** Start with a captured scalar that
   escapes a helper. Give references allocation identity and offset.
   Keep the visited key immutable and comparable. Start with a full-copy
   reference and exact equality, then measure sharing, journaling and
   collection. Check equality after a merge, rollback and relocation.
   A hash collision must never merge distinct states.

   [Fresh and borrowed cells](calls.md#how-a-call-resumes) now pass in
   typed storage, including two closures that share a cell. Repeated
   allocation at one loop site still needs general storage.
4. **Join the two representations.** Implement just the slice operations
   for the following test here. A fixed actor passes a slice of two
   integers with capacity two to a compiled helper. The helper keeps a
   pointer to the second element across a pause and returns it. The
   caller also keeps a view starting at that element. Start the element
   at 7. After the pause, choose whether to append a third element to
   the original slice, then write 9 through the returned pointer.

   | Branch | Second element of current slice | First element of saved view |
   | --- | ---: | ---: |
   | Keep backing array | 9 | 9 |
   | Grow backing array | 7 | 9 |
   | Restore to pause | 7 | 7 |

   Explore in both orders, force collection while suspended and replay
   each branch from the same saved state. Compare typed and general
   storage in the new compiler with the model. Run this under `Run`
   with [runner traps](../../compiled_machine_test.go). Prove a completely
   fixed scenario still avoids the heap path. Extend the same test to
   aliases in closures in B2 and queued messages in D2. Derive roots,
   access sets and undo records from the same layout.

   [ViewCallbacks](../../compiled_view_closure_test.go) and
   [LocalClosures](../../compiled_local_closure_test.go) combine growth,
   relocation, closure aliases and replay under the guarded boundary.
   The [guarded comparison](../../internal/ssac/testdata/structcase/view_closure_test.go)
   walks fixed and managed storage together over all 280 schedules.
   It checks offers and merges in both directions for the initial
   snapshot and 60 reached states. Each layout restores the choice
   after the two helpers pause, with either writer going first.
   A [buffered message](../../internal/ssac/testdata/boundary/queue_test.go)
   keeps the pointer, closure and slice alive after the sender returns.
   Both memory settings and all three snapshot modes reproduce the
   original schedules when the append choice is replayed in both orders.

If the mixed design imposes a per-step allocation or a measurable copy
cost on the fixed controls, isolate the dynamic fields before extending
the operation set. Do not fork the semantics of calls or scheduling.

### B. Go operations

| Order | Remaining work | Acceptance cases |
| --- | --- | --- |
| B1 | Input-dependent loops and exits, safe operand order, full aggregate arguments and returns, named types, conversions, floating-point, complex values, string and range semantics | [Go behavior](../../internal/modeltest/gobehavior_test.go), operand-order seeds, invalid UTF-8, narrow overflow, swapped phi operands and 386 widths |
| B2 | Mutable closure environments, method values, generic instantiations, variadics, interface boxing, typed nils, assertions, switches and indirect dispatch | Two closures share one cell, two factory calls keep distinct cells, two concrete receivers resume after the same call site. Reject an unresolved reachable target with its call path |
| B3 | Dynamic arrays, pointers, slice growth and copy, maps and iteration, equality and identity through interfaces and collection | [Map tests](../../internal/modeltest/map_test.go), overlapping backings, nil writes, composite keys, repeated append after restoring a branch |
| B4 | Conditional and repeated defers, named returns, panic replacement, direct `recover`, runtime faults, `Goexit` and error trees | [Recovery tests](../../internal/modeltest/recover_test.go), deferred blocking, divide by zero with an active defer, same-text panics with different concrete types, `errors.Is` and `As` through custom unwraps |

[The combined fixture](../../internal/ssac/testdata/dynamic/compiled_test.go)
now runs `exercise` through `Run` with both legacy runners trapped.
The [graph check](../../compiled_maps_test.go) matches the interpreter.
All three compiled modes complete two runs with seven states and seven
steps. The fixture combines a recursive call, a generic receiver,
interface dispatch, a [map of pointers](maps.md), overlapping slices
and recovery from a bounds fault. Its timer and shared-memory cases
remain open under D.

Track the remaining math, bytes,
strings, formatting and standard-library operations against the
[modeled operation registry](../../model_intrinsic.go) and the
[documented scope](../model.md#scope). Carry over the restrictions on
external effects and unsafe operations with explicit diagnostics.

### C. Configuration and setup

* **Separate source selection from run inputs.** Extend the
  [builder](../../boundary_build.go), [cache](../../boundary_cache.go)
  and [registration](../../boundary_child.go) together. Key a variant by
  source graph, build settings, concrete signature and choices that change
  reachable code or instrumentation. Test two replacements at the same
  source line, changed imports, external tests, trimmed paths, moved
  literals, stale binaries and concurrent table rows. Resolve declarations
  by object and position. Report ambiguous registrations.
* **Cover every [`ModelConfig` field](../../model.go).** Compile
  `Overlay`, `Replace`, `Reject`, `Yield`, `Sentinels` and `Pools` into
  the correct variant. A `Reject` call fails when reached. Bind
  `ReusePools`, heap, call, instruction and goroutine limits at runtime
  where the layout allows. Implement `FreshGlobals` with modeled package
  initialization and isolate searches from host writes. Compile distinct
  `SharedMemory` instrumentation. Test both pool policies, source mutations
  and concurrent searches with different limits. The [reference
  mode](boundary.md#reference-mode) runs through the compiled state
  table. [Comparison mode](boundary.md#comparison-mode) checks full
  copies against tracked mutations. Keep an independent check of
  generated operations through migration.
* **Compile the full constructor.** Handle input-driven branches, loops,
  conditional allocations and registrations, multiple variable groups
  and helpers returning pointers. Preserve evaluation order, late writes
  to captured cells, group indices and failed setup diagnostics. Expand
  [case binding](../../internal/ssac/case.go) to more named and nested
  inputs and aliases. The [synchronization checks](../../compiled_sync_input_test.go)
  cover zero fields and reject in-use values at binding. Keep
  `TestCaseSyncFields` and `TestCaseSyncFieldsInUse` in the guarded run.
  Route `History` signatures to E before interpreting them as case data.

[RunWithVariants](boundary.md#declaring-source-variants) now
declares the build inputs before launching the child. Parallel rows
can select different edits of one helper. The host and the default
machine keep the original implementation. The [cache regression](../../boundary_cache_test.go)
covers changes to imports visible only in the overlay. Direct calls
and known local value receivers use the replacement chosen by
analysis. The [actor call tests](../../internal/ssac/testdata/variants/control_test.go)
cover discarded `Reject` results and one scheduling point per `Yield`.
The analysis records the original direct calls before redirection.
A named setup or a literal inside a package function, method or named
package variable can move within an edited file. The [shifted setup
tests](../../internal/modeltest/shifted_setup_test.go) check the actor
label even when another setup occupies the original line. Edits inside
the setup body preserve the binding if its enclosing declaration
otherwise matches. The [case binding tests](../../internal/ssac/testdata/variants/input_test.go)
cover pointers, nested named fields from different packages, aliases
and generic arguments across overlays in ordinary and linear cases.
Changed enclosing declarations, deferred calls and function values
still need a binding proof. Keep these diagnostics until a test
demonstrates the matching host and variant identities.

### D. Scheduling and reductions

Run D1 and D2 on existing typed layouts first. D3 and D4 need references
and resumable callbacks. Each step must retain the ordinary schedule
when fine-grained scheduling is disabled.

1. **Memory and synchronization.** The [compiled memory tests](boundary.md#shared-memory)
   cover captured scalars, helper aliases and runtime indices into
   arrays and overlapping slices, including synchronization history.
   Rebinding a slice leaves pending accesses on their original
   backing. Case inputs include values and immutable pointers. Keep stack
   accesses local. [Locker calls](../../compiled_rwmutex_test.go) include
   direct and captured `sync.Locker` and `RWMutex.RLocker` receivers.
   [Condition tests](../../compiled_mutex_test.go) cover read and write
   reacquisition after notification with both memory settings.
   [Try-lock tests](../../compiled_trylock_test.go) cover successful
   and failed attempts, including writer reservations. A [reader
   exit](../../reduction_test.go) can change a parked release's
   choices without changing the count. Both public access sets and
   recorded steps now mark the affected mutexes as written. Check
   the [guarded release choices](../../internal/ssac/testdata/readerowner/program_test.go)
   when changing how the model records ownership. The guarded
   package runs 14 [`TestLitmus`](../../internal/modeltest/litmus_test.go)
   scenarios with the same reductions as the original tests.
   Cover arrays of locks, `Once` variants, wait-group reuse and atomic
   pointers and values. Compare [`randomLocks`](../../internal/modeltest/random_test.go),
   including failed try-locks. Support changes to the condition locker
   and try-locks alongside RWMutex conditions.
2. **Channels.** Fixed [aliases](channels.md#limits) and directional
   helper arguments share the original queue, including when a setup
   loop creates multiple queues. Support changing channel identity,
   runtime nils, pointer and aggregate payloads, competing closers,
   blocked sends, repeated selects, range and close faults. Preserve
   send evaluation, offer order, queue and handoff choices through
   restore. Use [the three channel graphs](groups.md#channel-scheduling-differences)
   and all [dining philosopher cases](../../examples/philosophers/forks_test.go).
   The latter also need indexed mutexes and conditional setup.
3. **Dynamic actors.** Implement `go` in setup and actors, argument
   evaluation in the parent, `WaitGroup.Go`, child slot reuse, handle
   ownership, `Gosched`, completion and deadlock. A stale handle must
   never control a later occupant. Check [actor handles](../../internal/modeltest/actor_handles_test.go),
   dynamic scripts, blocked instances and the configured slot limit.
4. **Time and cancellation.** Fixed actors can [sleep for a computed
   duration](../../compiled_clock_test.go). A nonpositive duration
   continues in the same step. A paused actor keeps its wake deadline,
   so sleeps that started at different times can share a state.
   Scripts can advance to the next deadline while earlier wakes remain
   runnable. A [captured timestamp](../../internal/ssac/testdata/clock/program.go)
   keeps the instant read during setup or at an earlier actor step.
   Fixed actors support `Now`, `Since`, `Until`, duration conversions and
   the time methods `Add`, `Sub`, `Before`, `After`, `Compare`, `Equal` and
   `IsZero`. A fixed actor can keep several `time.After` channels across
   steps. Each delivers its own deadline once, even when received
   out of order. An abandoned timer can advance the clock until it
   fires. A loop can reuse a slot for an immediate receive. An actor
   can stop and reset a local `time.NewTimer`. When the model offers
   a gap before either operation, other actors can run while logical
   time stays fixed. A local `time.NewTicker` with a positive constant
   interval can drive the clock while its actor waits for a tick.
   After missed periods it delivers the first tick and keeps the
   original phase. The [arithmetic tests](../../model_time_test.go) compare
   saturation and large instants with the interpreter. Clock moves and timed actors
   conservatively conflict with all other actions. Add pending events,
   simultaneous expirations, shared timer handles, callback
   slots and timed starts. Then add context trees, deadlines, values,
   causes, cancellation propagation and `AfterFunc`. Compare
   [timer order](../../internal/modeltest/timer_order_test.go),
   `randomTimers`, cancellation histories and `TestNamedScript`.
   Add `sync.Map`, pool reuse and remaining modeled synchronization
   with the same per-operation scheduling tests.
5. **Reduction proofs.** Start each new operation with full exploration
   and conservative effects. Derive and verify dependency sets, journal
   writes and actor permutations, including observers, enabled peers,
   pending messages, callbacks and time. Distinguish a valid program
   with no safe optimization from a false user assertion of symmetry.
   Exercise entry reduction, partial order, dynamic order, DPOR, lane
   exchange, compact rollback and automatic selection. Keep the existing
   restrictions on progress searches. Check legal combinations under
   `Verify` and invalid ones for explicit rejection.

### E. Checks, diagnostics and replay

| Deliverable | Work and completion test |
| --- | --- |
| Observers | Add `Transition`, `Can` and `Waiters`, including read-only probes and rollback after a failed probe. Use [progress tests](../../internal/modeltest/progress_test.go) and compare edited callbacks against direct search, including known states and zero-step replay |
| Contracts | Compile type invariants, preconditions, postconditions, old values, assertions, lock ownership and declared lock order through helpers, defers and panic exits. Run [contract failures](../../internal/modeltest/contract_test.go) and all four [bank setups](../../examples/lockorder/bank_test.go). Keep the current rejection until every implicit check runs |
| Linearizability | Bind [`CompileLinear` and `CompileLinearCase`](../../history.go) separately from ordinary case input. Preserve operation identity, values, order and unfinished calls across snapshots. Compare `TestRecordedCalls`, unfinished histories, failing reference steps and symmetry |
| Failure reports | [Source changes](../../internal/ssac/changes.go) cover scalar fields in nested records and arrays, including pointer case inputs. Extend them to slices, maps, dynamic references and packed lanes. Recover stack sites, synchronization history and wait graphs. Compare the cause, type, values and locations from the same minimized replay in text, HTML and generated regression tests |
| Replay and persistence | [Explicit native replay](boundary.md#native-replay) covers group labels, named choices, copied inputs, terminal progress failures, one assertion site and a single constant scalar actor panic. Extend to implicit operations, child identity and dynamic panic payloads. Test saved schedules, edited machines, parallel search and checkpoint resume. Reject incompatible source or state identity before resuming |

### F. Tools and migration

1. **Use one package builder.** [The CLI](../../cmd/schedtest/run.go)
   now delegates compilation to [`Run`](../../boundary.go) and
   `RunBenchmark` in ordinary and [compiled-only builds](boundary.md#compiled-only-builds).
   [Mixed packages](../../cmd/schedtest/main_test.go) can combine Go
   source overlays with native gates. [CPU profiling](../../cmd/schedtest/profile_test.go)
   combines samples from the host and compiled children. Preserve
   coverage of replay, filtering, cancellation, exit codes, JSON,
   cache invalidation, instrumentation, cleanup and parallelism as
   the old runners come out. Package initialization, `TestMain` and
   code outside the callback can run in both processes.
2. **All nine examples that used generated plans now run from source.** The
   [race](../../examples/race/race_test.go) and [indexed](../../examples/indexed/indexed_test.go)
   tests and benchmarks now run compiled searches without generated
   files. [Historical comparisons](../../compiled_schedule_baselines_test.go)
   load their saved plans only in test overlays. The [warehouse](../../examples/counter/counter_test.go)
   compares the stock after every native and compiled step on all
   70 recount schedules, including actor entry. The [ledger](../../examples/ledger/ledger_sched_test.go)
   checks deferred audits on both return paths and all three receipt
   splits across 80 schedules.
   The [barrier](../../examples/barrier/pool_sched_test.go) and
   [signal](../../examples/signal/signal_sched_test.go) examples call
   their original constructors and methods. Their graph tests compare
   630 and seven schedules respectively. The [mailbox](../../examples/mailbox/mailbox_sched_test.go)
   starts each delay at actor entry. All 3,972 timed schedules agree
   with the interpreter. Sorting both groups with their condition wait
   bits reduces the untimed four-actor search from 115 states to 47.
   Managed frames, inferred symmetry and explicit declarations agree.
   The `selectcase` tests now check model schedules for handoff,
   buffering and cancellation. Its old plan (revision `b884ccc1`)
   loads only in historical comparisons. The [row buffer](results.md#row-buffer-scheduling)
   now runs both transfer setups and the interruptible benchmark in a
   compiled child. [The native helper example](../goroutines.md#moving-native-helpers-off-schedgen)
   uses `State.Add` and `Actor.Enter` without a generated wrapper.
3. **Review the [migration table](boundary.md#moving-tests-to-run)
   before switching defaults.** Check the remaining plan callers and
   CLI flags against the available replacements.
   Prefer full-copy and differential checks over compiled machines for
   reference modes. Identify which guarantees would change. Require a
   migration decision for every incompatible public call or stored
   format. Do not silently ignore flags or claim identical semantics
   for comparison modes that share a new implementation.

## Performance and build cost

Freeze workload inputs before measuring. Compare the same checks,
choices, reductions and completion conditions. Publish the fastest
supported settings separately from matched settings.

The [latest repeated searches](results.md#repeated-searches-after-paging-wide-snapshots)
meet the timing targets on six matched graphs.

| Workload | Results and remaining comparisons |
| --- | --- |
| PageHits | Full copies took 66% of the saved plan time at 1,120 states and 2,804 steps. Repeat after changing general storage |
| Latency | Copies of packed buckets took 42% of the compact plan time at 2,994 steps. Measure sparse writes without a provable stride |
| JobResult, QueuedResult and Stream | Full copies took 28%, 17% and 20% of the model time on the [matched graphs](results.md#matched-channel-searches). The [different schedgen workloads](groups.md#channel-scheduling-differences) remain unmatched |
| Row buffer | Repeated copies took 22% of the model time with 18 allocations. [First searches](results.md#paged-snapshots-on-the-first-search) took 23% directly, 38% with storage reports and 46% with checkpoints. Paging cut first direct allocations from 1,473 to 103. Public IDs still retain about 246 kB more than the model. The [saved plan](results.md#row-buffer-scheduling) explores a different graph |

The [outcome checks](baseline.md#can-saved-channel-schedules-be-shortened)
preserve both traces. The channel examples agree on terminal values,
but removing steps cannot translate 38 QueuedResult and 104 Stream
schedules while preserving the result. Transfer also has 31,125,216
complete saved schedules that replay as incomplete model prefixes.
Use these differences to test migration diagnostics. A faster
search over fewer paths cannot close a performance gate.

* Follow the [paired timing procedure](../compiled-overlay.md#5-retire-both-backends).
  Use at least 20 alternating pairs on an idle machine, report the paired
  median and bootstrap upper 95% bound. The proposed retirement targets
  are at most 1.00 and 1.05 respectively **on every matched group**.
  An unmatched graph remains open. Compare dynamic workloads without
  plans against the default model, including Transfer and SparseHeapWarm.
  Investigate any significant slowdown above 5% or new per-step allocation.
  The [snapshot traces](results.md#saving-suspended-frames-and-binding-literals)
  match on live registers, heap stores and collection decisions.
  [Sharing generated blocks](results.md#sharing-managed-block-bodies)
  brought fresh SparseHeap below the default allocation count.
  The [latest managed comparison](results.md#binding-deferred-arguments-and-return-pairs)
  puts all four workloads inside both targets. Transfer has little
  margin. Its confirmation ratio was 0.997 with an upper bound of
  1.004. Repeat across builds before changing defaults. The
  [block length study](results.md#ending-managed-blocks-at-changes-of-control)
  found a benefit in isolation that did not persist across builds.
  Compare call dispatch and binding costs across package sizes. Keep checking
  exact budgets and resumption after suspension, callback entry,
  panic and deferred calls.
* Retain the [24 allocation checks](results.md#do-transitions-allocate).
  Separately measure CPU, allocation sites, escapes, bytes retained per
  state, peak memory, generated source and executable size. Include
  checkpoints and the public ID view in long runs.
* Repeat the [build study](results.md#building-the-row-buffer-tests)
  on a package with many unrelated setups. Keep package-wide
  discovery when reachability is uncertain. In rowbuffer, generating
  only the selected setup saved 16 ms on a miss. Reusing the whole
  package binary saved 349 ms. Include selection analysis, checks
  for source variants, cache invalidation and changes of test filter
  in the next comparison. Require the same tests and outcomes.

## Release checklist

- [x] **Behavior for the migration suite.** The [retirement checks](retirement.md#behavioral-checks)
  cover the model callers and source variants. Keep the saved dynamic
  observations and frame traces, prefix comparisons, negative tests,
  replay cases and minimized fuzz seeds when changing the compiler.
- [x] **Independent checks.** The native comparisons, saved fixtures
  and [runner agreement](../../internal/modeltest/agreement_test.go)
  passed. The ordinary, race, shared-memory crosschecks and focused
  linux/386 checks include the reruns described in the report.
  `ModelCompare` and `Verify` exercise different properties.
- [x] **Language coverage for the pinned selections.** The
  [production runs](results.md#coverage-and-integration) match all 320
  standalone programs and 302 standard-library tests. Both backends
  agree on why each of the other 44 tests was skipped. The study also
  covers 211 top-level workflows and nine upstream tests
  from errgroup and semaphore at x/sync v0.25.0. Keep the exclusions
  visible when reporting support for external packages.
- [x] **Performance and usability on the matched workloads.** The
  [paired runs](retirement.md#repeated-searches) cover six fixed and
  four managed workloads. Unmatched historical graphs remain outside
  the comparison. CLI and plain Go tests run without saved generated
  files. Account for the [build costs](retirement.md#build-cost)
  when choosing a package or per-test boundary.
- [x] **Compiled-only audit.** Run the suite with legacy registration
  and interpreter dispatch disabled. The [package results](results.md#compiled-only-package-audit)
  account for all root tests and the complete model suite.
- [x] **Separate CLI and graph tests from plan generation.** The
  [pinned comparison](#pinned-comparison) keeps the old CLI and generator
  tests. [Handwritten machines and native Go](results.md#checking-the-cli-and-independent-references)
  provide independent answers for the current graph and agreement tests.
- [x] **Remove legacy code.** The compiler emits Go for both managed
  frames and fixed snapshots. The register interpreter, generator,
  plan registry and generated Go files have been removed. The agreement
  fuzzer keeps native Go as an independent reference. The remaining
  `Plan` API runs handwritten machines and supplies native setups.

## Pinned comparison

Run `sh docs/compiled-overlay/reference.sh` from a checkout containing
`6e6945b575d4fa67fa7b8cb73eba8eca0bf1b98c`. The script extracts that
revision into a temporary directory, runs the original generator,
compiler and CLI suites, then runs the agreement seeds and the atomic,
lane and mutex graph comparisons there. It leaves the working tree
alone. The historical benchmark builder uses the same script with
`--plan`, a fixture name (`atomics`, `lanes` or `mutex`) and a temporary
output path ending in `_test.go`.

Use `sh docs/compiled-overlay/reference.sh --interpreter` to run the
dispatch, binding and dynamic checks from `b884ccc1`. The archived
source supplies its own interpreter and original comparison tests.

The pinned run checks the historical behavior on the current toolchain.
Run the current tests separately to check changes in SSA. Use the same
inputs and compare the results before treating a timing as equivalent.

## Verification during implementation

Run these checks from the repository root. The model package uses
`CompiledTestMain` to build its child. Leave the private `schedtest_ssa`
tag to that build. The first four commands are opt-in surveys.
Retain verbose survey logs and compare the identities of accepted sites.
Set `SCHEDTEST_STUDY_INVENTORY` to a new directory to save `single.json`,
`cases.json`, `package.json` and `configurations.json` from the first three
commands. In a later run set `SCHEDTEST_STUDY_BASELINE` to the earlier
directory and use a fresh output directory. Previously successful
sites must keep their outcomes. A moved anonymous setup requires review. Guarded tests have
stable fixture IDs. A filter that skips a previous success also fails
the comparison.

```sh
export SCHEDTEST_STUDY_INVENTORY="$(mktemp -d)"
SCHEDTEST_STUDY_COVERAGE=1 go test -timeout 25m -count=1 -v -run '^TestCompiledFixedCoverage$' .
SCHEDTEST_STUDY_COVERAGE=cases go test -timeout 25m -count=1 -v -run '^TestCompiledFixedCoverage$' .
SCHEDTEST_STUDY_PACKAGE=1 go test -timeout 60m -count=1 -v -run '^TestCompiled(FixedPackage|ModelConfigurations|Declared)$' .
SCHEDTEST_STUDY_ALLOCS=1 go test -count=1 -v -run '^TestCompiled(Transition|Frame)Allocs$' .
go test -count=1 -run '^Test(CompiledDynamic|CompiledExplicitFrames|CompiledSharedReturns|CompiledFrameResults|CompiledRecursiveFrames|FixedCellResults|CompiledMatchedSchedules|CompiledRowBufferSchedules|CompiledChannelSchedules)$' .
go test -timeout 20m -count=1 -run '^Fuzz(RunnerAgreement|ModelValues)$' ./internal/modeltest
go test -timeout 60m ./...
go test -race -timeout 60m . ./internal/modeltest
go test -tags crosscheck -timeout 60m . ./internal/modeltest ./examples/...
go vet ./...
```

The root package builds many temporary binaries. When a single run
exceeds its timeout, list the selections with the same build flags and
run disjoint groups with anchored names. At `5fe83d0e` on linux/amd64,
`go test -race -tags crosscheck -list . .` listed 799 tests, examples
and fuzz targets. Splitting the list round-robin across nine processes
with GOMAXPROCS=3 and a 20 minute timeout per process ran all 799
names. Check each group against its verbose run events. There were
788 passes and 11 opt-in studies skipped. Run the package audit,
allocation checks and [corpus and workflow comparisons](results.md#coverage-and-integration)
separately with their study flags.

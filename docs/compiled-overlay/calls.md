# Suspending calls in typed snapshots

A pause inside a helper now preserves the caller's live arguments,
locals and pending returns. The [call tests](../../research_call_test.go)
cover branches, loops, multiple scalar results, bounded recursion,
local closures and channel transfers. The recursive channel case
can resume at three different depths, including after a handoff from
a different actor.

## How a call resumes

The [compiler](../../internal/ssac/calls.go) gives each invocation a
private graph. It splits the caller at the call and reconnects each
return to a common continuation. Just like a phi at a branch, a
return slot takes one input from each incoming edge. Parallel moves
preserve swaps. The original SSA and its dominator tree remain available
to check back edges. Expanded bodies count toward the loop budget.

On the inline path the program counter identifies the caller chain. A saved
frame needs only the live values at that point. Each scalar type has
as many fields as its peak live count. The same field may hold a
different register at the next pause. A fresh frame literal clears
unused fields. References keep their own relocation metadata, and lane
frames keep the field order used for worker comparisons.

* [Direct recursion](../../internal/ssac/recursive.go) needs a guard
  against zero, a nonnegative literal or bounded Choose result for
  the first depth, and a decrement of one on every recursive edge.
  Only the final expansion specializes the branch to the base case.
  The compiler limits expansion to 32 levels and 65,536 instructions
  per actor or check. There is no runtime stack for unbounded calls.
* [Local closures](../../internal/ssac/closure.go) capture scalar cells.
  Aliases see subsequent writes. Two calls to a factory allocate
  distinct cells. A choice between two known targets saves one bit
  on the incoming edge. Arguments are evaluated once before dispatch.
  A captured actor needs an immutable binding. The compiler rejects
  an escaping closure, a nil alternative or a mutable actor cell.
* [Deferred updates](../../internal/ssac/result.go) to named scalar
  results run in reverse order. Each invocation has its own cells.
  These defers must be registered in the entry block and may only
  perform straight-line work on the results. Deferred mutex unlocks,
  [channel closes](channels.md#agreement-and-replay), [atomic stores](atomics.md)
  and [WaitGroup completions](waitgroups.md)
  share a separate stack. A deferred store can pause during unwinding.
  A scalar panic keeps the original function, source line and payload
  type. General recovery and dynamic receivers remain open.
* Channel arguments must resolve to known setup channels. The
  [transfer tests](../../internal/ssac/testdata/dynamic/frames_test.go)
  check the receive value and success flag after handoff and close.
  They also call the recursive helper from the general storage study.
  The full scenario there still needs maps, interface dispatch and
  recovery from a bounds panic.

## Callback and element arguments

A helper can pass a callback to another helper or return a closure
that calls it later. The compiler tracks the original target and its
captured cells through each invocation. If a closure captures the
callback parameter by address, one store must initialize it before
every use. The [callback tests](../../research_callback_test.go) check
two distinct bindings of the same wrapper, a choice between functions
and a pause inside a callback that updates its caller's variable.

In TestUnusedCallback a constant false guard keeps a formatting call
unreachable. The compiler follows a known path through a helper when
it leads straight to a return. It keeps argument evaluation and the
instructions before and after the branch. A runtime choice still
requires both paths to compile.

An actor can pass the address of a scalar array or slice element
through a helper. The saved backing and offset identify the element
on resume. The [element tests](../../research_element_test.go) pass
the same pointer twice to a generic helper, then repeat the call at
a chosen index. In RebindElement a second actor appends to the slice
while the helper is paused. The next store still updates the original
array. With shared-memory scheduling the append can even copy the
array before the first store.

Helpers can take a bounded slice of scalars and return an element
address directly or in a tuple. Each return edge copies both the
pointer and its backing and offset. In ReturnElement the saved view
reads 9 on either branch. The current slice reads 7 after growth
and 9 without growth. ReturnMoved publishes two arrays at one site.
Collection can move an array while the pointer is in the helper or
after it has returned.

[LocalClosures](../../research_local_closure_test.go) keeps a view and
an element address in two actor-local closures. Each binding must have
one initialization before use. The backing array can still change
through either alias. A nested reader sees the writer's update after
the current slice grows or another actor replaces the published view.
Both layouts agree on 51 states, 104 transitions and 280 schedules.
The shared-memory check explores the merged graph and verifies the
remaining reads for each pair of append choices.

An [assertion inside a helper](../../research_assertion_test.go) uses
the helper's source position and function name. The compiler checks
the variadic backing on the original SSA use lists before expanding
each call. It saves the scalar operands that are live across a pause
during argument evaluation. A second user of the variadic backing or
a boxed pointer still prevents compilation.

The [scalar cell tests](../../research_cells_test.go) cover pointers to
fresh helper locals. A private cell gets a backing slot with offset
zero. Returning its address materializes the pointer and the backing
identity together. Two calls to the same generic function must return
distinct cells. Two results referring to the same local must stay
aliases. Publishing a cell gives it a relocatable address so collection
can follow a saved pointer. A helper can also return an address borrowed
from an actor or a setup variable. A setup field keeps its original
identity even when another return path selects an actor-local cell.
A nil alternative and repeated allocation at the same loop site still
need support.

A single-block factory can return multiple known closures sharing one
scalar cell, or a closure and an address. CounterPair checks that a
second call has independent storage. The [view test](../../internal/ssac/testdata/structcase/view_closure_test.go)
returns closures bound to a slice and a pointer into it. These bindings
must remain unchanged, including in nested closures. The pointed-to
element can change. Two actors publish arrays, suspend and choose
whether to append. After writing 9, the original view reads 9 on both
branches and the grown slice reads 7. The guarded test restores the
choice and replays both orders. Both layouts match both model modes
over 60 states, 122 transitions and 280 exhaustive schedules.

[Publication tests](../../research_publish_result_test.go) follow
returned addresses into shared variables and pointer arrays. When the
return selects between two local allocations the compiler reserves
space for both sites. The collector follows only the selected backing
through a saved pointer.

[Bounds tests](../../research_element_test.go) check the fault type,
source and value for a negative index, a large unsigned index, a
shortened slice and a scaled choice. Inlining preserves the runtime
type of a constant index even on an untaken branch. The compiler
omits checks for proven ranges. An actor index that could fault while
a defer needs to run still requires unwind support.

## Explicit caller frames

The [frame study](../../research_frame_test.go) selects a direct helper
by its SSA function. It uses the same expanded graph for liveness and
effects. The [generated caller frame](../../internal/ssac/continuation.go)
keeps the return block and live caller operands separately from the
helper's temporaries. Movable references stay in the shared roots so
collection can update them. Each return supplies its result to a common
switch that resumes the selected caller. The [result tests](../../research_frame_results_test.go)
cover scalars, element addresses and record fields in one or more
return slots, including discarded results.

For [scalar helpers](../../internal/ssac/shared.go) with direct Step and
Choose calls, the compiler can now emit one body for several invocations
in an actor. It binds even literal arguments to parameter registers.
The helper PC identifies the suspension and the caller PC identifies
the return block. The compiler retains separate paths for liveness,
instruction charges and effect analysis. A shared PC includes writes
on every possible return. The [SharedReturns test](../../internal/ssac/testdata/fixed/shared.txt)
checks both PCs, the delivered values and the access mask of a step
that writes different variables at its two destinations.

FramedCalls calls the same helper twice. The second call must preserve
the first result and the caller's original choice. Both the explicit
and inline forms match the model over 29 states excluding entry, 36
transitions and eight schedules. The study also checks a loop, both
append branches in ReturnElement, relocation in ReturnMoved and a panic
after suspension. A missing target fails the build.

[Bounded recursion](../../research_frame_recursive_test.go) has two
forms. With one self call and a depth guard at
entry, a [typed stack](../../internal/ssac/stack.go) saves the live
values across the self call. Each level returns to the same block.
The depth proof sets the stack capacity. Entry moves the parameters in
parallel, so an argument swap works. Return clears the popped slot
to keep dead values out of state comparisons. The [stack test](../../internal/ssac/testdata/fixed/stack.txt)
checks the same PC at three depths on the way down and again on the
way up. [StackWrite](../../internal/ssac/testdata/fixed/stackwrite.txt)
checks that a recursive return and a competing actor both declare
their writes to the same field.

The [multi-caller tests](../../research_stack_callers_test.go) share
one body between calls with different starting depths. The longest
expansion sets the capacity even if the first call reaches the base
case immediately. A caller PC selects the return block and the live
roots to trace. StackCallers checks both return stores against competing
writers over 110 schedules. StackPointerCallers keeps the first result
as the only reference to a published array across the second call.

For literal depths the compiler subtracts the occupied depth from
the starting value at that call site on each resume and return.
DeepSum needs only a [one-word caller](../../internal/ssac/testdata/fixed/stackdepth.txt)
for all 16 levels. If the actor uses a Choose result again after the
call, the helper can recover its countdown from that saved field.
This cut StackChoice from 120 to 88 bytes on amd64. If a call consumes
the choice, [StackConsumedChoice](../../internal/ssac/testdata/fixed/stackconsumed.txt)
checks that the compiler saves and clears the per-level values.

The [pointer stack tests](../../research_stack_roots_test.go) pass
indexed addresses through two calls. A shared parameter can refer to a
different array at each depth. Its access mask includes every possible
base and each predecessor of the shared code. The collector traces
occupied stack entries alongside the actor's live views. StackLastOwner
keeps an allocation alive with only one saved pointer. StackSwapRoots
swaps two offsets and checks every write and popped slot across all
70 schedules. [StackMixed](../../internal/ssac/testdata/fixed/stackmixed.txt)
alternates between published and private arrays. A private array drops
out of the snapshot as soon as the last caller releases it.

[StackResult](../../internal/ssac/testdata/fixed/stackresult.txt)
returns one element address. The caller pauses with that result
before writing through it. The same return register can refer to a
fixed array at one depth and a published array at another. The test
changes the publication order at both pauses and again after return to
the actor. [PublishDepth](../../internal/ssac/testdata/fixed/stackpublish.txt)
checks each combination of returning a parameter or forwarding the
child's result. Only the selected array survives publication.

[StackTupleCallers](../../research_stack_tuple_test.go) returns two
addresses and a scalar, swaps the parameters on each recursive edge
and discards a different pointer at each actor call. The shared
return registers must carry both offsets. The test moves the backing
array on both sides of each return and writes through one result to
check the other. The inline and shared graphs both have 112 states,
196 transitions and 3,432 schedules. StackDiscardTuple checks that
the writes survive when the first caller ignores the entire tuple.

Both model modes agree at every prefix with default scheduling.
SharedMemory adds over two billion schedules to StackSwapRoots alone.
For the two-writer publication tests we explore the entire graph with
state merging under each reduction and run Verify from the parked
writers. The compiled graphs run Verify from entry.

With several [self calls](../../research_stack_tree_test.go), each
occupied level saves the PC of the return block. The compiler identifies
each call by its original SSA instruction. The level reuses typed fields
across destinations. Only the selected PC's addresses participate in
relocation and liveness. An unused zero address can otherwise keep the
first private array alive. Sharing the fields cut StackTreeChoice from
120 to 104 bytes on amd64 and from 60 to 52 on 386.

[DeepTree](../../internal/ssac/testdata/fixed/deeptree.txt) visits
all 64 leaves of a depth-six tree after an initial depth-zero call.
The shared stack holds at most six pending calls. StackTreeChoice
pauses between the calls and after the second return. StackTreeRoots
retains a pointer from the first return through the second call,
including relocation by the other writer. Both compiled layouts
match the model over 84 states, 144 transitions and 924 exhaustive
schedules. Both [locate the offending call](../../research_stack_tree_test.go)
when the second edge keeps the same depth or skips zero.

The [package test](../../research_frame_boundary_test.go) forces
frames for three setups and keeps an inline caller of the same
recursive helper. It exercises `RunTest` with both earlier runners
disabled, compares typed and state ID searches and repeats each
manual resume from the same saved state.

Other recursive helpers still use separate expansions with a known
parent return PC. Examples include deferred changes to named results,
a handoff and a closed channel.
GuardPrefix pauses before the depth comparison. The compiler moves
that prefix into the caller of the final specialized expansion.
Sharing that block would run the pause twice.

At `2de8da34` on linux/amd64, shared recursion reduced the generated
Go source for Recursion from 7,219 to 5,116 bytes. DeepSum, with 16
recursive calls, fell from 20,039 to 3,509 bytes. Both measurements
include the same model adapter. Analysis still expands each depth and
the existing call and instruction budgets apply.

The [allocation check](../../research_transition_test.go) uses the
same discovery and 25 measured passes as the [transition study](results.md#do-transitions-allocate).
With Go 1.27.5 on Linux both layouts took zero allocations per measured
pass. Reusing the caller's fields outside the helper cut FramedCalls
from 88 to 72 bytes on amd64. Sharing the recursive body increased
Recursion from 80 to 88 bytes compared with separate explicit
expansions. Recovering literal countdowns cut the explicit DeepSum
snapshot from 192 to 56 bytes. Sizes include padding.

| Scenario | Steps | Inline amd64 bytes | Explicit amd64 bytes | Inline 386 bytes | Explicit 386 bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| FramedCalls | 36 | 64 | 72 | 32 | 36 |
| Recursion | 75 | 72 | 88 | 36 | 44 |
| DeepSum | 18 | 168 | 56 | 84 | 28 |
| Trees | 5 | 40 | 64 | 20 | 32 |
| DeepTree | 66 | 80 | 144 | 40 | 72 |
| StackTreeChoice | 68 | 56 | 104 | 28 | 52 |
| StackTreeRoots | 144 | 240 | 264 | 124 | 144 |
| StackTreePrivate | 3 | 88 | 112 | 44 | 56 |
| StackRoots | 64 | 176 | 176 | 92 | 96 |
| StackSwapRoots | 64 | 176 | 184 | 96 | 104 |
| StackPrivate | 10 | 88 | 96 | 44 | 48 |
| StackMixed | 64 | 216 | 216 | 108 | 112 |
| StackResult | 100 | 216 | 192 | 116 | 108 |
| StackCallers | 97 | 72 | 72 | 36 | 36 |
| StackZeroFirst | 6 | 48 | 56 | 24 | 28 |
| StackZeroSecond | 6 | 40 | 56 | 20 | 28 |
| StackPointerCallers | 196 | 232 | 240 | 128 | 128 |
| StackPrivateCallers | 7 | 128 | 128 | 68 | 68 |
| StackChoice | 18 | 72 | 88 | 36 | 44 |
| StackTupleCallers | 196 | 296 | 248 | 164 | 140 |
| StackDiscardTuple | 7 | 128 | 120 | 72 | 64 |
| Multi | 23 | 56 | 64 | 28 | 32 |
| Records | 14 | 72 | 80 | 36 | 40 |
| FrameAddresses | 9 | 80 | 96 | 48 | 52 |
| ReturnElement | 4 | 72 | 80 | 40 | 44 |
| ReturnMoved | 36 | 144 | 160 | 80 | 88 |
| ViewCallbacks | 122 | 240 | 256 | 136 | 144 |
| LocalClosures | 104 | 240 | 256 | 136 | 144 |
| FreshCells | 9 | 72 | 88 | 40 | 44 |
| PublishCell | 28 | 112 | 128 | 60 | 68 |

## Frame transition costs

Only the study requests explicit frames. Keep inlining in ordinary
`RunTest`. Of the nine workloads below, only DeepSum was faster with
frames. Its literal countdown takes one word for all 16 levels.
StackTupleCallers saved 48 bytes per key at almost the same speed.
DeepTree had the largest source reduction and the largest slowdown.
Check full search time and build cost before selecting a layout
from source or snapshot size.

At `3a745000`, the [harness](../../research_frame_bench_test.go)
compared every offer, label and target ID in discovery order before
timing. Both layouts produced identical graphs with the earlier
runners disabled. Each [timed pass](../../internal/ssac/testdata/fixed/framebench.txt)
offers every actor in each reachable state and resumes every variant.
Discovery, invariant checks and state interning are outside the timer.
Both layouts took zero allocations per pass in every sample.

| Scenario | Inline ns/step | Explicit ns/step | Change | Inline Go bytes | Explicit Go bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| FramedCalls | 13.50 | 17.45 | +29.22% | 4,841 | 4,674 |
| Trees | 14.00 | 18.54 | +32.39% | 5,204 | 3,775 |
| DeepTree | 14.57 | 26.14 | +79.38% | 76,742 | 4,331 |
| StackTreeChoice | 17.39 | 22.45 | +29.09% | 10,828 | 7,296 |
| StackTreeRoots | 28.75 | 39.51 | +37.40% | 13,786 | 10,578 |
| DeepSum | 23.25 | 14.94 | −35.73% | 19,942 | 3,412 |
| StackChoice | 16.64 | 23.30 | +39.95% | 7,912 | 5,133 |
| StackTupleCallers | 35.10 | 35.30 | +0.57% | 17,023 | 12,421 |
| Recursion | 18.48 | 23.07 | +24.84% | 7,120 | 5,023 |

These are benchstat medians from [20 rounds](frame-samples.csv)
with Go 1.27.5 on linux/amd64, AMD Ryzen 9 9950X3D2. Each sample
starts a fresh process for 200 ms. Even rounds reverse the workload
and layout order. All comparisons had p < 0.001 on this machine.
The generated source sizes exclude the benchmark and model adapter.
To repeat this comparison and retain both binaries and graphs, run

```sh
export SCHEDTEST_STUDY_BENCH="$(mktemp -d)"
GOMAXPROCS=1 taskset -c 12 go test -timeout 10m -count=1 -v -run '^TestStudyFrameBenchmarks$' .
(cd "$SCHEDTEST_STUDY_BENCH"/frames-* && benchstat inline=inline.txt explicit=explicit.txt)
```

## Returning a record

In the [readCursor mutation](../../internal/modeltest/mutation_test.go),
tryRecv suspends on an atomic load. One branch returns a zero record.
The other fills a local record and returns a copy. The caller reads OK
and Value through field addresses on different branches.

The [compiler](../../internal/ssac/returns.go) binds each field to a
scalar register and copies the bindings on a whole-record load.
Overwriting the original after a pause leaves the copy intact.
A return can mix records and scalars. Each incoming edge supplies all
the fields, including zeros for an empty result.

This path accepts private records with 1 to 64 scalar fields, no blank
fields and no escaping addresses. A named record must be local to the
package and pass the contract check. Writes must occur in the block
that allocates the record. Reads can occur in later blocks. The
[tests](../../internal/ssac/testdata/structcase/returns.go) cover a
generic helper called twice, an alias, a closure over a mutable input
and a loop with a mixed return tuple.

## Checking the graphs

The first build guards both old runners. It runs copied, compact
with audit, exhaustive and verified reduction searches. A second
build walks every choice at every prefix with the default model
and Interpret. The [comparison](../../internal/ssac/testdata/fixed/graph.txt)
checks labels, variants, both directions of state merging, invariants
and termination. Selected counts follow.

| Scenario | Compiled states | Transitions | Exhaustive schedules |
| --- | ---: | ---: | ---: |
| FramedCalls | 29 | 36 | 8 |
| SharedReturns | 35 | 35 | 8 |
| Multi | 20 | 23 | 4 |
| FrameAddresses | 7 | 9 | 4 |
| FreshCells | 8 | 9 | 2 |
| CellPair | 6 | 9 | 4 |
| PublishCell | 19 | 28 | 20 |
| BranchCalls | 101 | 164 | 428 |
| NestedBranches | 34 | 46 | 16 |
| Recursion | 61 | 75 | 15 |
| DeepSum | 18 | 18 | 1 |
| SwapDepths | 5 | 5 | 1 |
| StackWrite | 10 | 13 | 5 |
| GuardPrefix | 3 | 3 | 1 |
| recursiveFrames | 10 | 13 | 4 |
| handoffFrames | 14 | 23 | 18 |
| closedFrames | 4 | 5 | 2 |
| Closures | 8 | 9 | 2 |
| SwitchClosure | 8 | 9 | 2 |
| ActorCapture | 8 | 9 | 2 |
| Callback | 6 | 7 | 2 |
| GuardedCallback | 3 | 4 | 2 |
| SelectedCallback | 4 | 5 | 2 |
| WrappedCallback | 8 | 9 | 2 |
| ElementArg | 12 | 13 | 4 |
| ArrayArg | 3 | 3 | 2 |
| RebindElement | 8 | 8 | 3 |
| ReturnElement | 3 | 4 | 2 |
| ReturnPair | 12 | 13 | 4 |
| ReturnMoved | 23 | 36 | 20 |
| TestProtectedMemory | 8 | 12 | 6 |
| Records | 11 | 14 | 4 |
| RecordClosure | 4 | 5 | 2 |
| RecordLoop | 3 | 3 | 1 |

NestedBranches is the one exception to equal state partitions. At
the second commit step, starting at 1 and adding 2 gives the same
continuation as starting at 3 and adding 0. The model keeps the
original input and visits 38 states in 50 transitions. The test
requires exactly four extra merges and walks all 16 schedules. This
case is excluded from the timing comparison.

The [panic tests](../../internal/ssac/testdata/fixed/panic.txt) replay
failures from model to compiled search and back. They compare the
path and typed cause after an optional pause and check the caller's
mutex after unwind. A local contract stub that looks like a constant
function must still produce a diagnostic. Inlining its Go body would
silently replace the modeled operation.

## Repeated searches

Each workload has the same number of states, steps and paths across
the three timed binaries. The table shows median microseconds per
complete copied search. Fixed reserves a separate field for every
saved register. Packed reuses scalar fields. The last two columns
compare the model with packed storage.

| Workload | Model µs | Fixed µs | Packed µs | Bytes | Allocations |
| --- | ---: | ---: | ---: | ---: | ---: |
| BranchCalls | 148.57 | 18.87 | 17.75 | 101,364 → 27,820 | 1,004 → 28 |
| Recursion | 44.71 | 11.12 | 9.84 | 9,076 → 25,068 | 170 → 28 |
| Closures | 9.26 | 1.73 | 1.74 | 4,148 → 3,588 | 37 → 18 |
| handoffFrames | 26.13 | 4.14 | 4.13 | 8,600 → 5,964 | 95 → 21 |

Compared with the default model, packed storage cut time by 78–88%
on these four searches (benchstat, p < 0.001 each). The largest
remaining cost relative to the model is bytes per search in Recursion.
The recursive actor used twelve integer fields before reuse and six
afterwards. Bytes fell from 40,428 to 25,068, still 2.76 times the
model. Time fell 11.49% for Recursion and 5.92% for BranchCalls.
Closures took 0.32% longer (p < 0.001 for all three differences).
The difference for handoffFrames was inconclusive (p = 0.49).

In a separate allocation profile, inserting the world key into the
[visited map](../../machine.go) accounted for 85% of allocated bytes
in the packed recursive search. Reserving 75 states for its 61 states
moved this cost to the initial map allocation. Bytes per search fell
to 14,796 and allocations to 21. This diagnostic uses advance knowledge
of the graph size. All timed rows above start without a size hint.

These are warm searches. The comparison excludes compilation, setup
and first use. These fixtures have no matching saved plan, so this
experiment cannot establish parity with schedgen.

## Reproduction

The [samples](call-samples.csv) use the sources at 3aba05a2 for model
and fixed, and 1867e75e for packed. The intervening panic change does
not affect these scenarios. The [harness](../../research_bench_test.go)
builds separate executables for the variants from the same fixtures.

```sh
tests='^TestFixed(Calls|ModelCalls|Recursive|ResultDefer|Closures|Callback|ElementArg|ElementResults|ElementBoundary|ElementPublication|IndexFaults|DeferredIndex|RebindElement|Panic|Loop)?SSA$'
go test -count=1 -run "$tests" .
go test -count=1 -v -run '^Test(Study(ExplicitFrames|FrameResults|RecursiveFrames|SharedReturns|StackRoots|PrivateStack|StackResult|PublishDepth|StackCallers|StackChoice|ConsumedChoice|StackTuple|StackTree|SiblingDiagnostic|FrameBoundary)|Fixed(CellResults|ViewCallbacks|LocalClosures|HelperAssertions)SSA)$' .
go test -count=1 -run '^Test(StackRootsSharedMemory|LocalClosuresShared)$' ./internal/ssac/testdata/structcase
SCHEDTEST_STUDY_ALLOCS=1 go test -count=1 -v -run '^TestStudyFrameAllocs$' .
GOFLAGS=-race go test -count=1 -run "$tests" .
CGO_ENABLED=0 GOARCH=386 go test -count=1 -run "$tests" .
export SCHEDTEST_STUDY_BENCH="$(mktemp -d)"
SCHEDTEST_STUDY_CALLS=1 SCHEDTEST_STUDY_BUILD=1 \
  go test -timeout 15m -count=1 -v -run '^TestStudyBenchmarks$' .
```

Use Go 1.27.5 on linux/amd64, AMD Ryzen 9 9950X3D2. Build with
GOMAXPROCS=8 and GOMEMLIMIT=4GiB. Run each binary in its fixture
package directory with GOMAXPROCS=1 pinned to CPU 12. Use structcase
for the first three workloads and dynamic for handoffFrames. Run
20 rounds, reversing workload and binary order on even rounds. Start
a new process for each sample with `-test.run=^$`, `-test.bench=^BenchmarkStudy`,
`-test.benchtime=200ms` and `-test.benchmem`. Check steps/op for every sample
and compare both baselines with the new fixed binaries using benchstat.

For the allocation check, add `SCHEDTEST_STUDY_SLICES=reserve` to
the call benchmark build. Run the fixed and reserved Recursion
binaries separately with `-test.benchtime=10000x`, a memory profile
per binary and `-test.memprofilerate=16384`. Inspect the alloc_space
samples for traversal.claim and Machine.Explore with go tool pprof.

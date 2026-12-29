# Suspending calls in typed snapshots

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [managed frames](boundary.md#which-compiled-code-runs) for calls outside these fixed layouts.

A pause inside a helper now preserves the caller's live arguments,
locals and pending returns. The [call tests](../../compiled_call_test.go)
cover branches, loops, multiple scalar results, bounded recursion,
local closures and channel transfers. The recursive channel case
can resume at three different depths, including after a handoff from
a different actor.

## How a call resumes

The [inline compiler](../../internal/ssac/calls.go) gives each
invocation a private graph. It splits the caller at the call and
reconnects each return to a common continuation. Just like a phi at a branch, a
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
  The inline compiler specializes the final branch to the base case.
  The compiler limits expansion to 32 levels and 65,536 instructions
  per actor or check. There is no runtime stack for unbounded calls.
* [Local closures](../../internal/ssac/closure.go) capture scalar cells.
  Aliases see subsequent writes. Two calls to a factory allocate
  distinct cells. A switch between known targets records the incoming
  edge in binary flags. Two alternatives still need just one bit.
  Arguments are evaluated once before dispatch.
  A captured actor needs an immutable binding. The compiler rejects
  an escaping closure, a nil alternative or a mutable actor cell.
* [Interface calls](../../internal/ssac/invoke.go) use the same selector
  for known local value receivers. The method must be a direct
  method of a known concrete record. A chain of local helpers can
  forward the receiver if each parameter has one use ending at the
  method call.
  At a join, fields computed on one branch receive zero on the
  other. Each conversion keeps its own copy across pauses. The
  [dispatch tests](../../compiled_invoke_test.go) cover two copies of
  a generic record, an empty record, a choice in the argument and a
  pause in each method. Pointer receivers, nil alternatives and
  loop-carried interfaces still need a more general representation.
* A [Once initializer](../../internal/ssac/once.go) can pause at a
  step or atomic operation. Other callers wait until the initializer
  returns, then skip the body. The [tests](../../compiled_once_test.go)
  check both graphs and reject unknown or nested calls, defers and
  possible panics. Unwinding would also have to complete the Once.
* [Deferred updates](../../internal/ssac/result.go) to named scalar
  results run in reverse order. Each invocation has its own cells.
  Straight-line closures registered in the entry block can
  [suspend during return or panic](#suspending-result-defers). Deferred mutex unlocks,
  [channel closes](channels.md#agreement-and-replay), [atomic stores](atomics.md)
  and [WaitGroup completions](waitgroups.md)
  share the unwind stack. A deferred store can pause during unwinding.
  A scalar panic keeps the original function, source line and payload
  type. General recovery and dynamic receivers remain open.
* Channel arguments must resolve to known setup channels. The
  [transfer tests](../../internal/ssac/testdata/dynamic/frames_test.go)
  check the receive value and success flag after handoff and close.
  They also call the recursive helper from the general storage study.
  The [combined scenario](maps.md#pointer-values-and-limits) also
  exercises interface dispatch and recovery from a bounds panic.

## Suspending result defers

On return, each deferred closure sees the evaluated result cells
and changes them before the caller resumes. The [recursive tests](../../compiled_deferred_frame_test.go)
check swaps and arithmetic across two ordered pauses, a second call
with the first pair still live, and a writer holding a slice element
while another writer replaces the published array. The compiler
can share the return PC when the actor binding stays immutable.
The [stack check](../../internal/ssac/testdata/fixed/deferstack.txt)
verifies the depth at each pause and that the popped roots disappear.
These helpers still use full expansion during analysis to count the
closure instructions at each return.

An explicit panic skips the normal return instructions. The compiler
keeps the active registrations until [unwinding](../../internal/ssac/defer.go).
It preserves the original panic payload through each pause or receive.
Private result arithmetic can disappear on this path only when
it cannot affect the operations or introduce a fault. The [panic
tests](../../compiled_defer_panic_test.go) cover 14 schedules, including
an inner call that panics between registrations. Only the earlier
defer runs on that exit.

A [blocking receive](../../compiled_defer_receive_test.go) can park
with either a pending return or a pending panic. Both layouts match
the model across 18 schedules per exit, including either order of
arrival and the handoff back to the parked actor. The ordinary
return consumes the value before the final adjustment. On panic
the receive still takes place before the original panic is reported.

The [limits](../../compiled_defer_limits_test.go) require immutable
actor and channel bindings, constant Step and Choose arguments and
a straight-line body. Conditional registration, a choice count
read from a result and division inside the adjustment still get
source diagnostics.

## Runtime faults and recovery

The [compiler](../../internal/ssac/fault.go) splits a block at a
potentially failing index, quotient or remainder when cleanup is
pending. Only the successful path executes the operation. The other
edge unwinds the registrations in force at that instruction. Lock
ownership, access masks and live registers follow both edges. Each
invocation keeps its own cleanup path when the fault can unwind a
different stack. An empty stack still uses an immediate check.

The [bounds tests](../../compiled_defer_bounds_test.go) take an address
through a generic helper and a shortened slice. The failing path keeps
the index and original slice descriptor across two deferred pauses.
Restoring each saved state after trying the other indices reproduces
the original location, index and length. Six of eight schedules fault.
The [division tests](../../compiled_defer_divide_test.go) park in a
receive and then pause again. Nine schedules report division by zero,
nine report remainder by zero at a different source line and 18
return an adjusted result. Both tests compare inline and explicit
frames with the model.

A result-free actor can defer a function whose only action is to
call `recover()` directly and discard its value. This turns the panic
exit into an actor return. Earlier defers still run. The [recovery
test](../../compiled_recovery_test.go) checks the final atomic store
after an explicit panic, an index fault, a zero divisor and an ordinary
return. Only the ordinary return publishes the helper result.
[RecoveryLoop](../../internal/ssac/testdata/fixed/recoveryloop.txt)
indexes the same slice before registration and inside a loop. The
first fault escapes. The second stops the actor after one loop pause.

A helper with one private named boolean result can defer a closure
whose only action is `failed = recover() != nil` or
`if recover() != nil { failed = true }`. Both return true on a panic.
Only the assignment writes false on an ordinary return. The
[recognizer](../../internal/ssac/recover.go) checks the builtin and
the store destination in SSA. A shadowed builtin, an indirect call,
a second use of the payload or an extra side effect fails the
[shape checks](../../compiled_recover_limits_test.go).

Each invocation joins its recovered and ordinary returns at the same
result slot. Unwinding finishes that invocation's earlier defers and
leaves the caller's registrations pending. The [result tests](../../compiled_recover_result_test.go)
check two calls over all 16 combinations of explicit panic, bounds
fault, zero divisor and ordinary return. In the nested case, the
compiled machine merges five states that the model keeps separate.
Both layouts match every offered step along all eight schedules,
including a second panic in the outer helper. The [callback tests](../../compiled_callback_panic_test.go)
also check the mutex release on the way out of a panicking callback.

A [deferred mutex acquisition](mutexes.md) can suspend before or
after recovery. The [replacement tests](../../compiled_repanic_test.go)
cover an actor defer that replaces a pending panic, including the
order of recovery and replacement. A void helper that recovers
directly can resume its caller. A wrapper whose sole action is to
call a second function that discards `recover()` leaves the panic
active. Deferring the builtin itself still fails model analysis.

### Reading a recovered value

[Payload recovery](../../internal/ssac/payload.go) supports a private
`any` captured by one immediately called closure. The closure must
register a direct deferred assignment of `recover()` in its entry
block. The call must dominate all reads of the cell. The compiler
checks every use and passes the observed scalar results through
return slots. No interface address becomes part of the snapshot.

The [tests](../../compiled_payload_test.go) compare with nil and
scalar constants and use comma-ok assertions to basic scalar types.
They distinguish a named integer from an ordinary integer with the
same value, check the zero value on failed assertions and pause
before reading the results. A runtime fault compares unequal to nil
and fails the scalar assertions. A normal return stores nil. A
deferred constant panic can replace either exit, even with a
deferred unlock before the recovery registration. The compiler
charges each result input to the expansion budget.

A nil interface passed to `panic` raises a non-nil
`*runtime.PanicNilError`. The caller can test the success bit of a
comma-ok assertion to `error` or `runtime.Error`. Both assertions
succeed for this panic and modeled runtime faults. Neither succeeds
for a method-free scalar or a normal return. A typed nil pointer and
the value returned by an error assertion still need separate handling.

Mutating the cell elsewhere, reading it before the call, inspecting
a runtime error's text and general conditional registrations still
need support.

## Callback and element arguments

A helper can pass a callback to another helper or return a closure
that calls it later. The compiler tracks the original target and its
captured cells through each invocation. If a closure captures the
callback parameter by address, one store must initialize it before
every use. The [callback tests](../../compiled_callback_test.go) check
two distinct bindings of the same wrapper, a choice between functions
and a pause inside a callback that updates its caller's variable.

In TestUnusedCallback a constant false guard keeps a formatting call
unreachable. The compiler follows a known path through a helper when
it leads straight to a return. It keeps argument evaluation and the
instructions before and after the branch. A runtime choice still
requires both paths to compile.

An actor can pass the address of a scalar array or slice element
through a helper. The saved backing and offset identify the element
on resume. The [element tests](../../compiled_element_test.go) pass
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

[LocalClosures](../../compiled_local_closure_test.go) keeps a view and
an element address in two actor-local closures. Each binding must have
one initialization before use. The backing array can still change
through either alias. A nested reader sees the writer's update after
the current slice grows or another actor replaces the published view.
Both layouts agree on 51 states, 104 transitions and 280 schedules.
The shared-memory check explores the merged graph and verifies the
remaining reads for each pair of append choices.

An [assertion inside a helper](../../compiled_assertions_test.go) uses
the helper's source position and function name. The compiler checks
the variadic backing on the original SSA use lists before expanding
each call. It saves the scalar operands that are live across a pause
during argument evaluation. A second user of the variadic backing or
a boxed pointer still prevents compilation.

The [scalar cell tests](../../compiled_cells_test.go) cover pointers to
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

[Publication tests](../../compiled_publish_result_test.go) follow
returned addresses into shared variables and pointer arrays. When the
return selects between two local allocations the compiler reserves
space for both sites. The collector follows only the selected backing
through a saved pointer.

[Bounds tests](../../compiled_element_test.go) check the fault type,
source and value for a negative index, a large unsigned index, a
shortened slice and a scaled choice. Inlining preserves the runtime
type of a constant index even on an untaken branch. The compiler
omits checks for proven ranges. DeferredIndex verifies that both
paths release the mutex, including the [fault path](#runtime-faults-and-recovery).

## Explicit caller frames

The [frame study](../../compiled_frame_test.go) selects a direct helper
by its SSA function. Liveness and effects use the same graph, which
can [summarize recursive calls](#bounded-tree-analysis). The
[generated caller frame](../../internal/ssac/continuation.go)
keeps the return block and live caller operands separately from the
helper's temporaries. Movable references stay in the shared roots so
collection can update them. Each return supplies its result to a common
switch that resumes the selected caller. The [result tests](../../compiled_frame_results_test.go)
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

[Bounded recursion](../../compiled_frame_recursive_test.go) has two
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

The [multi-caller tests](../../compiled_stack_callers_test.go) share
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

The [pointer stack tests](../../compiled_stack_roots_test.go) pass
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

[StackTupleCallers](../../compiled_stack_tuple_test.go) returns two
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

With several [self calls](../../compiled_stack_tree_test.go), each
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
schedules. Both [locate the offending call](../../compiled_stack_tree_test.go)
when the second edge keeps the same depth or skips zero.

The [package test](../../compiled_frame_boundary_test.go) forces
frames for fifteen setups and keeps an inline caller of the same
recursive helper. It exercises `Run` with both earlier runners
disabled, compares typed and state ID searches and repeats each
manual resume from the same saved state.

Recursive calls that communicate still use separate expansions
with a known parent return PC. Examples include a handoff and a
closed channel.
GuardPrefix pauses before the depth comparison. The compiler moves
that prefix into the caller of the final specialized expansion.
Sharing that block would run the pause twice.

At `2de8da34` on linux/amd64, shared recursion reduced the generated
Go source for Recursion from 7,219 to 5,116 bytes. DeepSum, with 16
recursive calls, fell from 20,039 to 3,509 bytes. Both measurements
include the same model adapter. At that revision the compiler still
expanded every call during analysis.

[Stack layout](../../internal/ssac/stack.go) now groups recursive
return PCs in one array. The largest destination determines the
element width, even when two sites are far apart. An individual byte
beside an int would still cost a word after alignment. In DeepTree
the actor PC and all six pending return PCs together occupy eight
bytes including padding. This cut the amd64 snapshot from 144 to
96 bytes and the 386 snapshot from 72 to 52. Popping a level clears
the PC along with the saved operands. [Collection](../../internal/ssac/collect.go)
consults the same PC when deciding which addresses may have moved.

The [allocation check](../../compiled_transition_test.go) uses the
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
| DeferredPair | 61 | 64 | 88 | 32 | 44 |
| DeferredElement | 100 | 160 | 176 | 84 | 96 |
| DeferredReceive | 23 | 104 | 112 | 72 | 76 |
| Recursion | 75 | 72 | 88 | 36 | 44 |
| DeepSum | 18 | 168 | 56 | 84 | 28 |
| Trees | 5 | 40 | 56 | 20 | 28 |
| DeepTree | 66 | 80 | 96 | 40 | 52 |
| StackTreeChoice | 68 | 56 | 96 | 28 | 48 |
| StackTreeRoots | 144 | 240 | 248 | 124 | 136 |
| SilentTree | 13 | 48 | 64 | 24 | 32 |
| MixedExitDepths | 63 | 64 | 56 | 32 | 28 |
| ChosenExit | 34 | 40 | 32 | 20 | 16 |
| DeepTreeRoots | 34 | 280 | 208 | 176 | 120 |
| PointerDepth | 116 | 184 | 112 | 108 | 60 |
| PointerResults | 38 | 112 | 88 | 68 | 52 |
| SilentRoot | 7 | 48 | 56 | 24 | 32 |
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

## Bounded tree analysis

The [frame compiler](../../internal/ssac/tree.go) bounds analysis
when all calls can share a body, the entry tests a proven countdown
and every self call decreases it by one. A literal or a bounded
choice can supply the initial depth. Each final edge keeps a leaf
to bind arguments and merge results. The generated stack still
executes the original depth.

For integer and boolean values with two straight return arms, one
complete level exposes every possible last pause. [Counting visits](../../compiled_depth_analysis_test.go)
shows three expansions for the depth-six binary tree, down from
127. A separate call with depth zero still contributes one.

Extra exits require a complete child. In [MixedExitDepths](../../internal/ssac/testdata/structcase/exit_cases.go),
the branch in the first call always reaches a leaf pause. In the
second call a child returns silently, so the preceding branch can
own the actor's store. A one-level cutoff loses that conflict.
[ChosenExit](../../compiled_exit_cases_test.go) also exercises two
different leaf pauses after a choice.

Element pointers introduce writes inside the helper. For straight
arms the analysis keeps at least two levels. With extra exits, one
level exposes silent returns and two expose both the possible last
pauses and accesses before the first pause. A third connects these
across calls. Cutting [SilentRoot](../../compiled_silent_root_test.go)
at two levels loses the branch's read and write conflicts.

The analysis may need more levels for pointer origins. With p pointer
parameters, a backing can reach any reachable parameter in at most
p − 1 hops. Keep the next edge to observe its results. Each of r
pointer results starts with at least one leaf parameter. Each level
adds at least one parameter to some result until the sets stop
changing. This needs at most r × (p − 1) more levels. The compiler
uses the larger of the pause bound and p + r × (p − 1), separately
at each actor call. The [rotation and tuple tests](../../compiled_pointer_depth_test.go)
check a result that reaches another array only after two calls.
[DeepTreeRoots](../../compiled_stack_tree_test.go) keeps a published
element live across a sibling subtree. It needs 15 visits for 63
calls. Passing a returned pointer into a later call prevents sharing,
so ForwardTreeRoot still expands all 32 calls.

Channel operations, loops in the helper and pauses before the guard
still require full expansion. A [comparison returned as a value](../../internal/ssac/testdata/structcase/depth_limits.go)
survives specialization even when its branch disappears.

The [limit tests](../../compiled_depth_limits_test.go) check three
different quantities. The depth limit of 32 includes the leaf.
Expansion charges all original SSA instructions including debug
references at each invocation. A subtree with fanout k costs one
body plus k times the cost at the previous depth. Before multiplying,
the compiler checks what fits in the remaining 65,536 instructions.
If the subtree would exceed either limit, the compiler follows the
failing path to report the call site. The loop budget counts emitted
instructions and elided operations, including the guard and each
jump into a framed helper. The tests vary charges from 1,048,575 to
1,048,577 in both layouts.

[Depth ten](../../compiled_depth_bench_test.go) visits 1,024 leaves
and completes 1,025 transitions without a transition allocation.
Its framed snapshot takes 128 bytes on amd64 and 68 bytes on 386.
Depth eleven exceeds the expansion budget in both layouts.

### Compiler cost by depth

The [compiler samples](depth-samples.csv) compare `29fd3bfb` with
`5f0c03b1`. Each timed operation starts with a previously analyzed
scenario and runs the fixed compiler through Go source formatting.
Loading the package, the initial model analysis, the Go toolchain
build and search are outside the timer.

The ratios use the time for the new compiler divided by the time
for the old one in the same round. Each ratio column gives the
median and [one-sided 95% upper bound](mutexes.md#reproduction).
Times and allocation counts are medians of 20 runs.

| Depth | Before µs | After µs | Ratio / upper | Before B | After B | Before allocs | After allocs |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 358 | 351 | 0.981 / 0.983 | 194,442 | 189,474 | 3,435 | 3,343 |
| 3 | 584 | 350 | 0.601 / 0.603 | 392,459 | 189,496 | 5,579 | 3,343 |
| 6 | 2,865 | 350 | 0.122 / 0.123 | 2,592,766 | 189,600 | 26,884 | 3,345 |
| 8 | 10,675 | 347 | 0.032 / 0.033 | 10,568,948 | 189,608 | 100,286 | 3,346 |
| 9 | 21,090 | 339 | 0.016 / 0.016 | 21,198,539 | 189,609 | 198,145 | 3,346 |
| 10 | 42,737 | 345 | 0.008 / 0.008 | 42,719,434 | 189,966 | 393,864 | 3,354 |

These rows use explicit frames. Median compiler time stayed between
339 and 351 µs as the tree grew from three to 2,047 calls. At depth
ten the new compiler wrote 3,855 bytes of Go, up from 3,795. The
inline control still expands the tree. Removing dead guard tests
cut its generated Go from 1,474,877 to 1,410,053 bytes. Its compiler
time went from 349.8 to 328.1 ms.

Use Go 1.27.5 on linux/amd64. The measurements used one idle CPU on
an AMD Ryzen 9 9950X3D2. Build both test binaries and run them from
the newer source directory so they load the same fixtures.

```sh
out=$(mktemp -d)
mkdir "$out/base"
git archive 29fd3bfb | tar -xf - -C "$out/base"
(cd "$out/base" && go test -c -o "$out/before.test" .)
go test -c -o "$out/after.test" .
for round in $(seq 1 20); do
  modes="before after"
  if [ $((round % 2)) -eq 0 ]; then modes="after before"; fi
  for mode in $modes; do
    GOMAXPROCS=1 taskset -c 12 "$out/$mode.test" -test.run '^$' \
      -test.bench '^BenchmarkFrameDepth$' -test.benchmem \
      -test.benchtime=100ms -test.count=1 >> "$out/$mode.txt"
  done
done
benchstat "$out/before.txt" "$out/after.txt"
```

### Compiler cost with silent returns and pointers

The [seven comparisons](frame-analysis-samples.csv) use the same
timer and paired procedure as the depth series. They compare the
compiler at `4fee0223` with `527394d5`. Both versions emit shared
frames. DeepTree already had bounded analysis in the
earlier compiler. The timings cover analysis and Go source generation
only. See [full searches](#full-search-costs) for runtime comparisons.

| Setup | Before µs | After µs | Ratio / upper | Before B | After B | Before allocs | After allocs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| DeepTree | 431.9 | 432.3 | 1.001 / 1.003 | 235,948 | 235,948 | 3,879 | 3,879 |
| SilentTree | 846.2 | 648.8 | 0.767 / 0.770 | 511,968 | 337,568 | 7,821 | 5,959 |
| MixedExitDepths | 807.6 | 745.6 | 0.924 / 0.927 | 410,936 | 365,153 | 7,318 | 6,763 |
| DeepTreeRoots | 3226.9 | 1465.7 | 0.455 / 0.457 | 2,774,722 | 920,410 | 24,512 | 12,381 |
| PointerDepth | 1197.6 | 1080.5 | 0.902 / 0.905 | 703,679 | 597,547 | 10,394 | 9,489 |
| PointerResults | 933.8 | 897.9 | 0.962 / 0.965 | 500,518 | 468,908 | 8,254 | 7,961 |
| SilentRoot | 2356.0 | 934.5 | 0.396 / 0.401 | 1,901,802 | 612,208 | 20,546 | 8,341 |

SilentRoot took 935 µs, down from 2.36 ms. DeepTreeRoots took
1.47 ms, down from 3.23 ms. Each now visits 15 calls instead of
63, and the compiler allocates about a third as many bytes. The
straight scalar control showed no significant difference
(p = 0.64).

To reproduce, use the commands above at `527394d5` with three changes.
Archive `4fee0223`, copy the measurement harness into that archive
before building the older binary, and select
`-test.bench '^BenchmarkFrameAnalysis$'`. Both binaries read the
same new fixtures from the working directory.

```sh
cp compiled_depth_bench_test.go compiled_machine_test.go "$out/base/"
```

## Frame transition costs

Only the study requests explicit frames. Ordinary `Run` keeps
inlining. In the first comparison, only DeepSum was faster with
frames. Its literal countdown takes one word for all 16 levels.
StackTupleCallers saved 48 bytes per key at almost the same speed.
DeepTree had the largest source reduction and the largest slowdown.
The [full search comparison](#full-search-costs) adds the visited table
and invariant checks after the changes to analysis and stack layout.

At `3a745000`, the [harness](../../compiled_frame_bench_test.go)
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
To repeat the original comparison at `3a745000`, run the following
commands. At `5f0c03b1` they also time the full search.

```sh
export SCHEDTEST_STUDY_BENCH="$(mktemp -d)"
GOMAXPROCS=1 taskset -c 12 go test -timeout 10m -count=1 -v -run '^TestCompiledFrameBenchmarks$' .
(cd "$SCHEDTEST_STUDY_BENCH"/frames-* && benchstat inline=inline.txt explicit=explicit.txt)
```

## Full search costs

At `5f0c03b1`, the [20 paired rounds](frame-search-samples.csv)
include both a pass over known transitions and a default search from
entry. The search builds its visited table and checks invariants.
All nine graph pairs matched. Each search reproduced its warmup
statistics on every iteration. Transition passes allocated nothing.

Each row gives median times. The ratios compare explicit with inline
in the same round and report the [paired median and 95% upper bound](mutexes.md#reproduction).
Both benchmarks ran in one fresh process per layout per round, for
200 ms each on the same idle CPU as the compiler study. These
measurements compare two compiled layouts on small scenarios. The
[retirement comparisons](implementation.md#performance-and-build-cost)
still need the plan and model workloads.

| Scenario | Inline ns/step | Framed ns/step | Step ratio / upper | Inline ns/search | Framed ns/search | Search ratio / upper |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| FramedCalls | 13.44 | 17.38 | 1.293 / 1.294 | 5,668 | 5,976 | 1.056 / 1.058 |
| Trees | 13.99 | 26.51 | 1.894 / 1.895 | 1,560 | 1,722 | 1.103 / 1.105 |
| DeepTree | 14.49 | 23.92 | 1.650 / 1.651 | 10,798 | 12,282 | 1.139 / 1.142 |
| StackTreeChoice | 17.36 | 16.47 | 0.949 / 0.949 | 6,902 | 8,220 | 1.193 / 1.195 |
| StackTreeRoots | 29.14 | 37.44 | 1.284 / 1.288 | 35,878 | 35,084 | 0.978 / 0.979 |
| DeepSum | 23.14 | 14.95 | 0.646 / 0.646 | 4,838 | 3,778 | 0.781 / 0.783 |
| StackChoice | 16.58 | 23.19 | 1.399 / 1.399 | 3,756 | 4,060 | 1.080 / 1.085 |
| StackTupleCallers | 35.03 | 35.25 | 1.006 / 1.007 | 55,973 | 45,647 | 0.816 / 0.819 |
| Recursion | 18.34 | 23.06 | 1.257 / 1.258 | 10,312 | 11,209 | 1.086 / 1.091 |

Full searches improved on three of nine workloads. DeepSum used
25 allocations per search with frames and 43 inline. StackTupleCallers
allocated 37,724 bytes per search with frames and 45,148 inline.
The full search was faster even though its transitions took almost
the same time. StackTreeRoots ran 2% faster with frames despite
slower transitions. Keep automatic frame selection off while the
other six searches take longer.

### Search profiles

Fixed-iteration CPU and allocation profiles compared the six slower
searches and StackTupleCallers. In each slowdown the largest increase
in allocation space was in [traversal.claim](../../machine.go), which
inserts the snapshot into the visited table. For StackTreeChoice the
key grew from 56 to 96 bytes and search allocated 4,096 more bytes.
Its transitions were 5% faster, yet search took 19% longer. The
largest increase in CPU samples was in the Go map hash function.
StackTupleCallers showed the reverse change in both profiles.
The generated transition code also cost more CPU in Trees, DeepTree,
StackChoice and Recursion.

Use the same iteration count for both layouts. The StackTreeChoice
comparison used the binaries from the [transition run](#frame-transition-costs)
and 950,000 searches per layout.

```sh
set -- "$SCHEDTEST_STUDY_BENCH"/frames-*
dir=$1
for mode in inline explicit; do
  f=$dir/StackTreeChoice.$mode
  GOMAXPROCS=1 taskset -c 8 "$f.test" -test.run '^$' \
    -test.bench '^BenchmarkFrameSearch$/^StackTreeChoice$' \
    -test.benchtime=950000x -test.benchmem \
    -test.cpuprofile="$f.cpu" -test.memprofile="$f.mem"
done
f=$dir/StackTreeChoice
go tool pprof -top -diff_base="$f.inline.cpu" "$f.explicit.test" "$f.explicit.cpu"
go tool pprof -top -sample_index=alloc_space -diff_base="$f.inline.mem" \
  "$f.explicit.test" "$f.explicit.mem"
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
not affect these scenarios. The [harness](../../compiled_bench_test.go)
builds separate executables for the variants from the same fixtures.

```sh
tests='^TestFixed(Calls|ModelCalls|Recursive|ResultDefer|Closures|Callback|ElementArg|ElementResults|ElementBoundary|ElementPublication|IndexFaults|DeferredIndex|RebindElement|Panic|Loop)?$'
go test -count=1 -run "$tests" .
go test -count=1 -v -run '^Test(Compiled(ExplicitFrames|FrameResults|RecursiveFrames|DeferredFrames|DeferredReceive|DeferredBounds|DeferredDivide|ActorRecovery|Recover.*|Payload.*|PanicReplacement|CallbackPanic|DeferredAcquire|DeferLimits|DeferPanic|SharedReturns|StackRoots|PrivateStack|StackResult|PublishDepth|StackCallers|StackChoice|ConsumedChoice|StackTuple|StackTree|SiblingDiagnostic|FrameBoundary|DepthAnalysis|DepthAccess|ExitCases|DeepTreeRoots|SilentRoot|PointerDepth|PointerResults|DepthLimits|FrameDepth|GuardedTree|ReturnGuard)|Fixed(CellResults|ViewCallbacks|LocalClosures|HelperAssertions))$' .
go test -count=1 -run '^Test(StackRootsSharedMemory|FaultSharedMemory|LocalClosuresShared)$' ./internal/ssac/testdata/structcase
SCHEDTEST_STUDY_ALLOCS=1 go test -count=1 -v -run '^TestCompiledFrameAllocs$' .
GOFLAGS=-race go test -count=1 -run "$tests" .
CGO_ENABLED=0 GOARCH=386 go test -count=1 -run "$tests" .
export SCHEDTEST_STUDY_BENCH="$(mktemp -d)"
SCHEDTEST_STUDY_CALLS=1 SCHEDTEST_STUDY_BUILD=1 \
  go test -timeout 15m -count=1 -v -run '^TestCompiledBenchmarks$' .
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

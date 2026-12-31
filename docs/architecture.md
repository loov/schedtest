# How the runners fit together

## Choosing an entry point

[Run](compiled.md) and `RunBenchmark` build a child binary for
compiled scenarios. [Test](goroutines.md) schedules real goroutines at
explicit steps. To compare the two, call `Both` inside `Run`. It runs
separate `native` and `model` subtests.

## Execution

The [builder](../boundary_build.go) loads the selected source into SSA.
The [flow analysis](../internal/compiler/flow/) determines operand order
and loop bounds. [Type queries](../internal/compiler/typeinfo/) track
local declarations and generic arguments.
The [package builder](../boundary_compiler.go) analyzes each setup once per
configuration. It collects the resumable blocks needed for managed
execution and, where possible, specializes the same graph into a
typed machine. The original Go test controls the search. A package
can compile all its tests at once with
[CompiledTestMain](compiled.md#compile-a-test-package).

The [native rewriter](../internal/compiler/native/) adds scheduling
gates to method calls requested by the CLI. The host test and its
compiled child see the same rewritten calls.

A source variant changes the modeled code while the test itself runs
as written. Declare edits with
[RunWithVariants](compiled.md#declaring-source-variants) or pass them
to the package's `TestMain`.

| Execution | State between choices |
| --- | --- |
| Typed snapshot | A Go value, copied or updated with a rollback journal |
| Managed frames | Interned snapshots of the heap, stacks and scheduler |
| Handwritten machine | The value returned by the transition function |
| Native Go | A fresh run that replays the prefix |

Both compiled layouts feed the [value search](../machine.go).
The [compiler](../internal/compiler/compile.go) emits Go for each step. An
actor saves its program counter and the values it needs after the
next choice. A helper can suspend too. The [stack layout](../internal/compiler/stack.go)
shares slots between calls that cannot be active at the same time.

When the compiler cannot bound snapshot storage, the search uses
managed frames. The [block emitter](../internal/compiler/general.go)
builds the reachable operations. The [runtime](../model_compiled.go)
invokes those blocks and handles suspension, instruction limits and
panic recovery. A machine with a typed layout can also use managed
frames for detailed replay and reduction checks.

The [native search](../search.go) explores schedules over real Go
code. Native and compiled steps can differ. Compare outcomes when
the two runners have different scheduling points. Compare state and
step counts only when both explore the same choices.

## Binding compiled code

When a selected test needs a build, the [builder](../boundary_build.go)
runs `go test -c` with an overlay and the private `schedtest_ssa` tag.
Tests with the same declared source variants can reuse the
[compiled binary](compiled.md#when-does-go-test-rebuild).

The build tag selects the host or child entry points at compile time.
In the child, `Check` and `Compile` use the same
[binding](../boundary_child.go) to resolve the setup and choose a
layout.
Requesting an instruction budget, for example, selects managed frames.
For typed snapshots the factory prepares scheduling and history once.
A search can then use typed snapshots directly. Checkpoints, storage
reports and memory limits require stable snapshot IDs.

The generated overlay has three parts.

* Each test package gets a [lookup function](../boundary_index.go)
  for its setups, including imported declarations. It matches the
  source position, literal or named form, declared variant and memory
  mode. The lookup handles absolute and trimmed paths separately when
  a line directive makes only one spelling ambiguous. Selecting an
  ambiguous position produces a diagnostic.
* Each distinct typed factory has a separate Go file so its imports
  stay local. Several setups can use one factory while retaining their
  own input, source offset and native replay plan.
* The entire binary shares one [block lookup](../boundary_general.go).
  The compiler and child order instructions and check operand widths
  the same way. Only the child assigns registers, computes liveness
  and binds deferred calls. It packs up to eight operation codes into
  a key and looks up the corresponding Go function.

A typed machine retains a copy of its source configuration for
delayed replay. For managed frames it loads the scenario package on
first use. All setups in that package share a physical position index
and the lines of any edited files.
The [graph cache](../model_graph.go) shares the analysis for a physical
file and byte offset, variant and memory mode. A line directive changes
the reported location but keeps that physical address. The cache keeps
only the most recent edited source variant so a mutation run can
release earlier programs. Existing machines keep their own graphs
alive and can still replay after eviction.

The graph binds each [compiled program](../model_program.go) once per
block table and execution mode. Optimized and reference execution have
separate bindings. Machines share the instructions and deferred call
descriptors. Each [execution](../model_state.go) owns its input, limits,
heap, stacks, saved registers and snapshots.

A program counter selects a block and entry offset, so a return or
wakeup can resume partway through a block. Each instruction checks its
own budget and shared accesses. The [frame tests](../internal/compilertest/boundary/frames_test.go)
cover recursive calls, parked closures and shared slices.

[Manual stepping](../boundary_child.go) and edited callbacks need
stable IDs for typed snapshots. The machine keeps its [ID table](../boundary_ids.go)
as long as callers can reuse those IDs. A normal typed search has a
separate [visited set](../internal/search/visited/) that it can release
when the search ends. Declare interchangeable groups before editing
the machine so both views start with the same offers and entry checks.

## Managed reductions

The optimized serial partial-order search records heap and clock accesses
as it runs each variant. When a reduction asks the model's `Access`
callback instead, it probes up to 16 variants per operation and treats
wider choices as conflicting with everything. Operations on the same
condition share a waiter set. If a step can move heap addresses, the
search compares both orders directly.

With `Symmetry` and indexed lanes, a serial search instead moves
independent lane entry steps up to the first mutex lock. A cached
read-only critical section can also run first if it returns to the same
lock, depends only on stable inputs and moves the lane key forward. A
conflicting write restarts the search with symmetry alone.

## Managed state storage

The model loads the active Go files with the Go toolchain and
type-checks imports from the same module. It converts reachable
functions to static single assignment (SSA) form. After setup, each
branch starts from a snapshot of the heap, actor stacks, timers and
wait queues. Pointers and slices keep their aliases across a step.

The setup heap stays at fixed addresses. After an actor allocates,
the model follows typed references from setup objects, stacks,
deferred calls and timers. It copies reachable dynamic objects in
reference order. An interior pointer keeps its offset. This makes
equivalent heaps compare equal across allocation orders. Collection
follows map values, buffered channel elements and interface receivers.
Canceled contexts leave the active deadline list.

For dynamic scalar slices, the collector tracks the furthest element
reachable through any live slice. It clears the remaining capacity if
no reachable operation can extend a slice of that element kind by
reslicing. Append overwrites these words before use. An interior
pointer keeps the entire allocation live. Capacity stays unchanged.

A pending timer keeps its callback alive even after the caller drops
the handle. A stopped or expired timer can be reset through a live
handle. Its channel may also outlive the handle. The collector traces
these references before dropping an inactive timer, including references
from other callbacks. It keeps setup timers at fixed indices for lanes.
A `context.AfterFunc` stop function holds a heap handle, so moving a
callback in the timer table leaves the stop function valid.
Timers that a step started with `time.After`, `NewTimer`, `Tick` or
`NewTicker` sort by the address of their channel, so it makes no
difference which actor started one first.

### When can workers trade places?

A [lane](performance.md#indexed-slices) pairs a worker with its
elements in the declared slices. Two workers can trade places if
swapping them and their elements leaves the rest of the state and
the behavior of every step unchanged.

For example, a worker can read `slots[id]` because the slot moves
with the worker. If it saves `&slots[id]` in a shared variable, the
[key](../model_lanerefs.go) pins that lane by including its position
until the reference disappears. The other lanes can still move.
A check such as `slots[0].ready` gives the first position a special
role. The search cannot merge states by swapping lanes in that case.

The key sorts each worker's continuation and slots together. Timers,
callback slots and dynamic allocations keep their identities. Setup
objects stay in place. Each lane's key records changes to its own
setup data and identifies references into that data by offset.

### How the analysis finds dependencies

A snapshot alone cannot tell whether an integer is an ordinary count
or the index of a worker. The [scan](../model_lanescan.go) follows
indices and choices through calls, closures and local writes. It
repeats until another pass adds no [facts](../internal/lane/).
`laneRole` records which registers and captured values name a lane,
so a choice can pin a worker even when there is no pointer to it.

The [position checks](../model_lanekept.go) follow values such as
`slots[0]` to branches, writes and scheduling points. If the scan
loses track of a reference, it assumes the reference can reach a
lane unless its type rules that out. `laneLoop` recognizes loops
whose result is independent of slot order. `laneScan.suspends`
identifies where another actor can run. When a modeled operation
calls user code, such as a custom `Locker` in `Cond.Wait`,
`laneBody.runsCode` follows that call too.

### How the search checks symmetry

The [checker](../model_lanecheck.go) tests three properties on
sampled states.

1. Swapping workers before a step gives the same result as swapping
   them after the step, including which actors can run.
2. States with the same key differ only by a permutation of workers.
3. For each skipped actor, a swap that leaves the state unchanged
   maps an explored actor to the skipped one.

The checker compares whole states. Comparing just the next steps of
two merged states could miss a difference that appears later, since
the search follows only one of them. A mismatch makes `Explore` retry
without symmetry. [Sampling](performance.md#checking-symmetry) can
miss a difference, so use `Verify` on small inputs.

The lane walk checks steps in `Resume`. Searches that retain state IDs,
including DPOR and graph recording, use `visitTest` in `Check`. A
handwritten machine uses `sampleSymmetry` after a successful search.
`Verify` and the `crosscheck` build tag compare the reduced search
directly. A retry would hide the discrepancy they need to report.
[TestSymmetryModes](../symmetry_modes_test.go) checks the choice of
strategy for each option, reduction and callback.

### Storage during a search

Each worker in an indexed symmetry search keeps runnable snapshots
along its current path. Workers share the visited index and transition
cache. Adding workers can slow a search because they serialize access
to interned values. The index sorts the lane IDs, interns each half
and records visited combinations in bitmaps. Each bit identifies both
halves and the shared memory exactly. Larger IDs require complete keys.

For small fixed heaps, the search can reuse a transition if the actor's
state, held locks, choice, time and every heap word the transition
touched still match.

For managed frames, a state key stores the heap layout and page roots,
actor IDs, clock, timers and failure status. Each actor ID identifies
a suspended stack and its wait and join addresses. Actors share
immutable frames. Sparse register changes refer to the
[base set](../internal/runtime/registers.go) for the suspension point.

The model appends keys to byte buffers in groups of 256 states.
A hash table maps 32-bit fingerprints to candidate state IDs. A lookup
compares the full key before reusing an ID. Growing the table moves
only fingerprints and IDs.

The model keeps two decoded states for stepping and comparing
neighbors. Backtracking or replay can reload any earlier state by ID.
The machine retains keys, actor records and pages for its lifetime.
Changing a [heap page](../internal/runtime/memory/) updates the path
to the root. The tree grows with the highest written page and shrinks
when high pages return to zero.

For linearizability checks, the model can reuse the sequential
prefix of the previous history up to the first changed or overlapping
call. The full-copy runner checks from the beginning.

## Compact storage

Compact search keeps one state and a journal of writes. A rolling hash
selects a bucket in the visited table, and the search compares all
component IDs to resolve collisions. A point update in a fixed array
changes only the nodes from the element to the root.

The [access analysis](../internal/compiler/access.go) assigns a bit to
each shared part that a step can change. When each worker owns one
element of a column, the [journal](../compact.go) can save that element
and its owner's frame under one ID. If a peer can access the element,
the journal tracks it separately.

## Checks for changes

Run `go test ./...` for the differential seeds and small exhaustive
comparisons. [Compiler tests](../internal/compilertest/) compare typed snapshots
with managed frames. For longer runs use `go test ./internal/modeltest -run '^$' -fuzz '^FuzzLaneFull$'`
or choose another target from the table.

| Target | Comparison |
| --- | --- |
| `FuzzLaneFull` | Symmetry against exhaustive search |
| `FuzzLaneShape` | Workers with setup data |
| `FuzzLaneSync` | Workers using contexts, timers and channels |
| `FuzzLaneWalk` | Two walks sharing a key |
| `FuzzIntegerSchedules` | Observable traces of generated expressions in Go and the model |
| `FuzzModelValues` | Arithmetic, overlapping slices, interface comparisons and recovered panics |

For value machines with changing resource dependencies, run
`go test . -run '^$' -fuzz '^FuzzReductions$'`.

When adding an operation, update the corresponding test cases.

- Add new kinds of references to slots to `carriedThrough` for
  `TestLaneContainers` and `TestLaneCarry`. `TestLaneOrigins` and
  `TestLaneOriginsCarried` cover reads of all slots, captured indices
  and comparisons with setup data. `TestLaneValues` checks how the
  analysis distinguishes numbers, lengths and addresses.
- Add an example of each supported SSA instruction to `laneThrough`
  for `TestLaneInstructions`. Add operations that end a step to
  `laneSteps`. The analysis assumes an instruction or modeled call
  can panic unless `laneBody.panics` or `total` rules it out.
  `TestLanePanics` needs a case in `panicking` for each panic text.
- Add a pattern to `goTexts`. Run `TestGoTexts` after a Go upgrade to
  compare values, panic messages and crashes without scheduling.

`TestGoCorpus` runs a small set of Go's regression programs from
`GOROOT/test` when installed. Each program must pass its own assertions
in compiled Go and then in a single compiled actor. To scan a trusted
Go source checkout, set `GOROOT_SRC` to its root and run

```sh
SCHEDTEST_GO_TEST="$GOROOT_SRC/test" go test -count=1 -v -run '^TestGoCorpus$' ./internal/modeltest
```

The scan looks for standalone `// run` programs with a nonempty main and
no imports, goroutines, init functions or output. The two runs use
separate binaries built with the active toolchain. The model uses
`FreshGlobals` and larger heap, call and instruction limits for Go's
stack and garbage collector tests. The scan reports rejected programs
and model limits as skips. The regular set requires every program to run.

`TestGoStdlib` runs selected tests from `GOROOT/src`, including compiler
regressions, runtime behavior and standard library APIs. It copies each
test and the declarations it uses into a temporary module. The compiler
fixtures share helpers across files. Tests for `container/heap`,
`container/list` and `container/ring` run with their implementations so
they can inspect private fields. The `sort` tests include Go's test-only
helpers for reversing a range and running heapsort. Both runs use the
original assertions. Base32 and base64 use the checkout's
`internal/byteorder` package inside the temporary module. The UTF-16 and
`math/bits` tests include constants that Go exports only in its test
build. The CSV writer and the 128-bit arithmetic in `net/netip` run
with their in-package tests. Reader tests that reach `io.Discard.ReadFrom`
run with both pool reuse policies.

For selected table tests the model runs each
`t.Run` callback synchronously with a fresh test handle. Any failed
assertion fails the comparison. Parallel subtests are unsupported.
The JSON wire tests run from the source of the experimental package
even without the experiment enabled. Where Go defines `InvalidTextError`,
three additional tables check literals, numbers and strings. In those
tables the model compares error structs by value and sentinels by
identity in place of `reflect.DeepEqual`. The scanner tests use the same
comparison for syntax errors. They run with both pool reuse policies
and omit the stack trace that Go collects for each case label.
A failure message can show the type of a composite argument in place
of its contents.

To include more standard library tests and discover nonempty compiler
tests under `cmd/compile/internal/test/testdata`, use a trusted checkout
and a compatible toolchain. With `GOROOT_SRC` set to the checkout root, run

```sh
SCHEDTEST_GO_SRC="$GOROOT_SRC/src" go test -count=1 -v -run '^TestGoStdlib$' ./internal/modeltest
```

This selects test sources. Imports come from the active toolchain.
The regular tests remain mandatory during a scan. Additional library
tests run in separate packages so their initializers cannot block the
regular tests. Only the additional tests can skip model compilation errors and resource
limits. A native skip, a failed assertion or an incomplete search fails the run.
The selection avoids assertions about allocation counts, random map
order and wall-clock progress. In particular, a long timeout in a Go
test can expire between two steps of a runnable actor in the model.

`BenchmarkTransfer` in `internal/modeltest` measures repeated searches on
a compiled machine.
`BenchmarkRetained` estimates live bytes per state after collection
for a fresh machine with a large, sparsely written slice. It includes
machine metadata. Use the same toolchain and machine for comparisons.

### Cross-check the compiled model

Set `ModelConfig.Mode` to `ModelReference` to keep a full copy at
each schedule prefix. `ModelCompare` checks an optimized step against
that copy at every prefix. What it checks depends on the layout.

* [Typed snapshots](../boundary_compare.go) compare the whole value
  returned by `Resume` with the result of a tracked mutation. The test
  audits the journal, rolls the mutation back and checks that the
  original state returns. It also compares actor offers, clock delays,
  check results and transition panics.
* [Managed frames](../model_reference.go) compare actor readiness,
  frame positions, clock, failures, panic types and scalar setup fields.
  The comparison excludes registers, pending timers, later allocations
  and words that hold references. The full copy retains unreachable
  objects and can hit the allocation limit first.

Both modes use the same compiled operations as the optimized search.
Neither merges prefixes, so `Options.Verify` rejects both. Use small
inputs or a path budget.

### Cross-check the search modes

`go test -tags crosscheck -timeout 20m . ./internal/modeltest ./examples/...`
checks the managed layout of each compiled scenario, including linear
cases and source overlays, with each applicable reduction, two workers
and `SharedMemory`. When a scenario also has a typed layout, the test
still runs that specialization. The additional searches use managed
frames. The cross-check runs `Verify` when exhaustive search finishes within 200 paths of
100 steps each. If the plain search stops after 5,000 paths, the check
runs up to 200 paths per mode that permits a path budget and replays
any failure. It cannot compare state counts on an unfinished graph.
A mode that disagrees with the plain search fails the test that owns
the scenario. `crosscheck.go` lists the scenarios that `SharedMemory`
is right to treat differently, with the reason. Allow time for the
initial compilation as well as the searches.

The [effects tests](../internal/compilertest/effects/) compare specialized traces against managed
traces for clock and setup operations and against both managed and
native traces for recoverable runtime faults.

Run `go test ./internal/modeltest -fuzz=FuzzRunnerAgreement -fuzztime=1m` to
compare native Go and compiled SSA on small programs. Each input
checks all 70 interleavings, including actor entry, in optimized,
full-copy and comparison modes, plus a lost update and a blocked receive. Go
minimizes failing inputs.

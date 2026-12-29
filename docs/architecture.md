# How the runners fit together

This page follows a scenario from setup through execution and state
storage. If you are writing a test, start with the [first test guide](first-test.md).

To follow a search in the source, start at [Check](../check.go).
The [interpreter](../model_compile.go) and [generator](../internal/compiler/scenario.go)
both feed the [value search](../machine.go). The [native search](../search.go)
runs goroutines and repeats earlier steps to reach a branch.

## Choosing an entry point

Start with `schedtest.Check(t, setup, schedtest.Options{})`. It uses a generated plan when
one is registered for setup. Otherwise it compiles the source. Use
`ModelConfig.Check` to force the interpreted runner or supply replacements.
For table tests, `CheckCase` copies a value into each scenario.

Use `Compile`, `CompileCase` or `CompileLinear` when you need the machine
itself. Call its `Explore` method to inspect an error or `Search` to fail
a test. Compilation fixes the scenario, while each search chooses its
own bounds and reductions. State IDs belong to one machine.

Use `Test` for native execution with explicit scheduling points. Its
error-returning counterpart is the package function `Explore`. Use
`Both` to run a scenario in separate `native` and `model` subtests.
The model uses compiled SSA inside `RunTest` and the interpreter outside it.

## Execution

A scenario describes actors and checks. The native runner starts real
goroutines. The other two runners expose a `Machine` to the same search
in `machine.go`.

| Runner | Who advances an actor | How a branch is restored |
| --- | --- | --- |
| Native | Go inside a synctest bubble | Start a new bubble and replay the prefix |
| Generated | Code emitted by schedgen | Copy a Go value or undo journaled writes |
| Interpreted | The SSA interpreter in schedtest | Select a saved state ID |

A serial value search runs the applicable checks after a step in this
order, starting with `Check`, then pending coverage goals, `CheckTransition`,
`Eventually` and, in a state without choices, `Terminal`. Once `Eventually`
holds, that path needs no further progress checks for it. Parallel workers
check safety first and a separate pass checks progress. A failing path
goes through `replay.go` to recover the first failure in serial order. `TestRandomReplay` compares the
two on machines whose callbacks fail in random states.

Keep choice numbering, replay, failure formatting and search options
shared. A machine supplies its own step locations and can supply field
changes for opaque snapshots. Both source tools use `internal/gosource`
for build selection and package imports. The native runner executes
Go code directly.

Before type checking, `internal/contract` turns the
[contract](contracts.md) comments of a package into Go code that calls
interpreter intrinsics.

## What the three runners do today

Native tests check the actual runtime and external dependencies. A
failure in the interpreter can be compared with the same setup on Go.
Native wakeups can run several goroutines between choices, so replay
uses a different traversal from a value machine.

Generated plans support bounded channels, select and compact rollback.
They remain useful for small fixed layouts and tight search loops.
The interpreter supports dynamic allocation and existing methods
without a generated actor API. It pays for compilation, instruction
dispatch and retaining snapshots.

## Cost of a four-actor counter

Run `go test ./examples/race -run '^TestCheck$' -bench '^BenchmarkPageHits$'`
to check the graph and time the current compiled search.
The historical results below are medians of five runs in one process, measured in December
2026 on an Apple M4 Max with Go 1.27.4. The times exclude generation
and loading the package source, which took 79 ms on the first run.

| Runner | States | Steps | Search |
| --- | ---: | ---: | ---: |
| Generated | 1,120 | 2,804 | 0.22 ms |
| Interpreted | 1,120 | 2,804 | 1.7 ms |
| Native replay of the generated plan | 1,120 | 14,156 | 14 ms |

The interpreter visits the same states and steps as the generated
plan. Replay repeats the steps leading to each branch, so it takes more
steps for the same states. `go test -run '^TestStudyGeneral$' -v .`
loads the saved plan and checks the counts in this table.

The [research plan for one compiled SSA backend](compiled-overlay.md)
aims to retire both `schedgen` and the interpreter while matching the
speed of generated plans and supporting most of Go. Today's plans give
us a baseline for direct field access, typed copies and compact rollback.
The interpreter provides a reference for dynamic state, scheduling
and replay during migration.

## Interpreted reductions

The optimized serial partial-order search records heap and clock accesses
as it runs each variant. When a reduction asks the interpreter's `Access`
callback instead, it probes up to 16 variants per operation and treats
wider choices as conflicting with everything. Operations on the same
condition share a waiter set. If a step can move heap addresses, the
search compares both orders directly.

With `Symmetry` and indexed lanes, a serial search instead moves
independent lane entry steps up to the first mutex lock. A cached
read-only critical section can also run first if it returns to the same
lock, depends only on stable inputs and moves the lane key forward. A
conflicting write restarts the search with symmetry alone.

## Interpreted state storage

The interpreter loads the active Go files with the Go toolchain and
type-checks imports from the same module. It converts reachable
functions to static single assignment (SSA) form. After setup, each
branch starts from a snapshot of the heap, actor stacks, timers and
wait queues. Pointers and slices keep their aliases across a step.

The setup heap stays at fixed addresses. After an actor allocates,
the interpreter follows typed references from setup objects, stacks,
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

Indexed symmetry sorts the actor continuations and their declared
columns together. Timers, callback slots and dynamic allocations stay
in the shared part of the key, with their identities unchanged. Building
the key follows the references in that part and in every actor. A lane
that something outside it refers to is pinned, which adds its position to
its key, so only the other lanes trade places. Setup data that belongs to
a lane stays in place as well. The key of a lane includes the words of it
that changed, with references to the lane's own data given by position.
No state shows how far an actor is through the slots, so a scan of the
code looks for actors that keep an index or a value of one slot over a
scheduling point, and for actors and invariants that check one position.
If it finds one, no lanes trade places. The result of an instruction
depends on a position if any operand does. `laneBody.visit` has the
exceptions. A value that leads to a slot at some position, or to several
slots in order, counts as such a value once an instruction loses track of
it. `laneScan.typed` decides that from the type, and yes is the answer for
whatever it does not know. `laneLoop` has the forms of loops whose result
does not, and `laneBody.memoryReads` lists what each instruction reads for it.
`laneScan.suspends` tells where a step can end.
`programCode` in the table of modeled calls names the code of the program that
a call runs, such as a Locker, and `laneBody.runsCode` scans it.

A number can name a lane as well as a reference can. The scan records which
registers hold a choice of a lane, and which registers and captured values
hold the index of a worker in code that other actors can run. `laneRole`
keeps that, and the key pins the lanes that these numbers name. The value of
a number never decides where it came from.

The scan can be wrong, so `laneChecker` tests its answer during the search. If
the step from a renamed state always leads to the renamed next state, every
reachable state is a renamed one that the search visits. A skipped actor needs
a swap with an explored one that leaves the state as it is. The tests take
whole states, not the pairs that the search merged, since the search drops one
state of each pair and never sees the steps that follow from it.

`Explore` starts the test in every mode that merges states. The lane walk
calls the checker from `Resume`, and `visitTest` wraps `Check` for the
searches that keep persistent states, which are DPOR, a recorded graph and
all searches of a `Group`. `untestable` refuses a compiled machine whose
callbacks changed. `sampleSymmetry` runs after the search of a machine that
the interpreter did not build. `Verify` and the `crosscheck` build tag set
`untested`, because they compare the merged states themselves and a second
search would hide what they look for. `TestSymmetryModes` fails for a new
option, reduction or callback until it knows about it.

Each worker in an indexed symmetry search keeps runnable snapshots
along its current path. Workers share the visited index and transition
cache. They serialize access to interned program data, so adding workers
can slow a search. The index sorts the lane IDs, interns each half and
records visited combinations in bitmaps. Each bit identifies both
halves and the shared memory exactly. Larger IDs fall back to complete
keys. For small fixed heaps, it can reuse an actor
transition after matching the actor's state, including the locks it
holds, the choice, time and every heap word touched by that transition.

The optimized interpreter uses the same exact key for state comparison
and restoration. It records the heap layout and page roots, actor IDs,
clock, timers and failure status. Each actor ID identifies a suspended
stack and its wait and join addresses. Actors share immutable frames.
Each suspension point stores one base register set. Sparse changes
refer directly to that base.

The interpreter appends keys to byte buffers in groups of 256 states.
A hash table maps 32-bit fingerprints to candidate state IDs. A lookup
compares the full key before reusing an ID. Growing the table moves
only fingerprints and IDs.

The interpreter keeps two decoded states for stepping and comparing
neighbors. Backtracking or replay can reload any earlier state by ID.
Keys, actor records, pages and other interned values stay in the machine
for its lifetime. Changed pages update the path to the root. The tree
grows with the highest written page and shrinks when high pages return
to zero.

When checking linearizability, the interpreter can reuse the sequential
prefix of the previous history up to the first changed or overlapping
call. The full-copy runner checks from the beginning.

## Compact storage

Compact search keeps one state and a journal of writes. A rolling hash
selects a bucket in the visited table, and the search compares all
component IDs to resolve collisions. A point update in a fixed array
changes only the nodes from the element to the root.

## Checks for changes

Use `go test ./internal/modeltest -fuzz FuzzLaneFull` after changing lane
keys, actor keys or cached steps. It compares symmetry with the full
search. `FuzzLaneShape` does the same for workers with setup data and
`FuzzLaneSync` for contexts, timers and channels, while `FuzzLaneWalk`
compares two walks that share one key.
Use `go test . -fuzz FuzzReductions` to check value machines with changing
resource dependencies. Run `go test ./...` for the differential seeds and small exhaustive
comparisons. `TestLaneContainers` passes every kind of value that leads to a slot
through every container, and `TestLaneCarry` combines them at random. Add new
kinds to `carriedThrough`. `TestLaneOrigins` has programs that read all slots
at once, keep an index in a closure or a choice, or compare what setup left
behind. `TestLaneOriginsCarried` combines them. `TestLaneValues` has programs
in which a number, a length or an address is not what it seems.
`TestLaneInstructions` needs a program in `laneThrough` for every kind of SSA
instruction that the interpreter supports. Add an operation that ends a step
to `laneSteps`. An instruction or a modeled call counts as one that can panic
unless `laneBody.panics` or `total` says otherwise. `TestLanePanics` needs a
program in `panicking` for every panic text of the interpreter.
Use `go test ./internal/modeltest -fuzz FuzzCopiedProgram` to vary
generated expressions. The oracle runs the compiled Go program and
compares its observable traces with the interpreter.
For faster input fuzzing, run
`go test ./internal/modeltest -run '^$' -fuzz '^FuzzInterpreterValues$'`.
The same function runs natively and in the interpreter on each input.
It compares arithmetic, the contents of overlapping slices and their
backing array, interface comparisons and recovered panics.
`TestGoTexts` compares values, panic texts and crashes of generated
programs without a schedule. Add a pattern to `goTexts` when the
interpreter learns an operation, and run the test after a Go upgrade.

`TestGoCorpus` runs a small set of Go's regression programs from
`GOROOT/test` when installed. Each program must pass its own assertions
in compiled Go and then in a single interpreted actor. To scan a trusted
Go source checkout, run

```
SCHEDTEST_GO_TEST=/path/to/go/test go test -count=1 -v -run '^TestGoCorpus$' ./internal/modeltest
```

The scan looks for standalone `// run` programs with a nonempty main and
no imports, goroutines, init functions or output. The two runs use
separate binaries built with the active toolchain. The interpreter uses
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

For selected table tests the interpreter runs each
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
and a toolchain compatible with its tests.

```
SCHEDTEST_GO_SRC=/path/to/go/src go test -count=1 -v -run '^TestGoStdlib$' ./internal/modeltest
```

This selects test sources. Imports come from the active toolchain.
The regular tests remain mandatory during a scan. Additional library
tests run in separate packages so their initializers cannot block the
regular tests. They can report interpreter compilation errors and
model limits as skips. A
native skip, a failed assertion or an incomplete search fails the run.
The selection avoids assertions about allocation counts, random map
order and wall-clock progress. In particular, a long timeout in a Go
test can expire between two steps of a runnable actor in the model.

`BenchmarkTransfer` in `internal/modeltest` measures repeated searches on
a compiled machine.
`BenchmarkRetained` estimates live bytes per state after collection
for a fresh machine with a large, sparsely written slice. It includes
machine metadata. Use the same toolchain and machine for comparisons.

### Cross-check the interpreted runner

`(schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(setup)` checks each prefix
against a second run with a full heap and stack copy. It compares
readiness, frame positions, clock, failures and scalar setup fields,
including atomics, mutexes, wait groups and times. It does not compare
registers, pending timers, objects allocated after setup or words that
hold references. The reference runner keeps garbage, so it can reach the
allocation limit first, which the search reports as a limitation.
`Mode: schedtest.ModelReference` runs the full-copy version alone. It keeps dead
registers and unreachable objects. Neither mode merges prefixes, so
`Options.Verify`, which compares states, refuses both. Use small
inputs or a path budget. The reference runner bypasses the optimized
register instructions. Both runners share the SSA front end and
synchronization rules.

### Cross-check the search modes

`go test -tags crosscheck . ./internal/modeltest ./examples/...` searches
the scenarios those tests compile, including linear cases and source
overlays, with each applicable reduction, two workers and `SharedMemory`.
It runs `Verify` when exhaustive search finishes within 200 paths of
100 steps each. If the plain search stops after 5,000 paths, the check
runs up to 200 paths per mode that permits a path budget and replays
any failure. It cannot compare state counts on an unfinished graph.
A mode that disagrees with the plain search fails the test that owns
the scenario. `crosscheck.go` lists the scenarios that `SharedMemory`
is right to treat differently, with the reason. The run takes over three
minutes, so it is not part of an ordinary `go test`.

Use `go test ./internal/compiler -fuzz FuzzSyncPlans` after changing how
the generator binds locks and OnceFuncs. It builds random programs that
alias, rebind and copy them, and compares each plan with the interpreter.

Run `go test ./internal/modeltest -fuzz=FuzzRunnerAgreement -fuzztime=1m` to
compare native Go and compiled SSA on small programs. Each input
checks all 20 observable interleavings in optimized, full-copy and
comparison modes, plus a lost update and a blocked receive. Go
minimizes failing inputs. Run the [pinned comparison](compiled-overlay/implementation.md#pinned-comparison)
for the old generated plans and interpreted registers.

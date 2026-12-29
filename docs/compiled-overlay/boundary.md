# Running compiled scenarios with go test

On the research branch, wrap the whole test in `schedtest.RunTest`.
Put setup, assertions, subtests and cleanup inside the function. Run
the package with ordinary `go test`. The branch uses the name RunTest
because [Run](../../run.go) already names the native run type.

```go
package counter_test

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestCounter(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(func(s *st.Scenario) {
			var n int
			s.Group("add", 2, func(a *st.Actor) {
				old := n
				a.Step("pause")
				n = old + 1
			})
			s.Invariant(func() bool { return n <= 2 })
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			stats, err := m.Explore(opts)
			if err != nil || !stats.Complete {
				t.Fatal(stats, err)
			}
		}
	})
}
```

For a single search, use `st.Check(t, setup, st.Options{})` inside
the boundary. An unsupported setup fails at Check or returns an error
from Compile. Calls outside the boundary in the original executable
keep their existing behavior.

## Which compiled code runs?

The builder emits [resumable Go blocks](../../internal/ssac/general.go)
for the reachable functions, including callbacks and setup. Where it
can prove a fixed layout, it also emits a specialized machine. A normal
search uses the specialization when available. Recursion, input-dependent
setup, escaping closures and dynamic goroutines can use [managed
frames](../../model_compiled.go). Both paths run generated Go.

The child loads the scenario package on first use of managed frames.
Before running setup, it selects [generated blocks](results.md#sharing-managed-block-bodies)
and binds operands for the entire call graph. Missing code fails
compilation. Each machine owns its heap, stacks and bindings. Identical
sequences of up to eight operations share code. A block ends at a
branch, return, panic, goroutine launch, channel operation or deferred
call dispatch. A call that finishes immediately can continue in the
same block. Each program counter selects a block and its entry offset,
so returning from a call or resuming a parked actor can enter in the
middle. Every instruction still checks its own budget and shared accesses.

The [frame bindings](../../model_fast.go) can read both operands of
a two-result return directly from registers or literals. A modeled
defer with one argument can capture it the same way when the
operation needs no separate callee. The defer statement saves the
value immediately, so changing a pointer later leaves the receiver
intact. The [frame tests](../../internal/ssac/testdata/boundary/frames_test.go)
exercise this across suspension and repeated calls.

Set `Goroutines`, `MaxCallDepth`, `MaxInstructions`, `MaxHeapWords` and
`ReusePools` inside the callback. A nonzero setting selects managed
frames even when a specialization exists. This keeps limits active in
setup and inside helper calls. [CompileLinear and CompileLinearCase](../../history.go)
also use managed frames and retain the test's sequential specification.
Both memory modes support all three storage modes.

[Fixed mutex groups](../../internal/ssac/lanes.go) can sort several
registrations independently. Their actor arguments must be unused,
their saved registers scalar and their operations limited to plain
mutexes, waits, broadcasts and local computation on supported fields.
Waiters carry their condition bits when they exchange places.
`Signal` assigns choices by waiter position, so groups that signal
still use managed frames for symmetry reduction.
[Verify](../../internal/ssac/testdata/fixed/lockgroups.txt) checks
each group's swaps independently of the generated key.

For lanes and groups without a fixed symmetry proof, optimized
compilation can bind a managed machine alongside the typed search.
Manual stepping and reduced searches use the model's access records
and state IDs. An unmodified ordinary or compact search can still
run on typed values. An explicit `Interchangeable` call selects the
same groups for copied and compact searches. Groups with a compact
journal and an invariant or saved predicate retain typed IDs so
wrappers around `Check` and `Terminal` can observe the journal.

The [differential test](../../internal/ssac/testdata/boundary/frames_test.go)
compares complete schedules from separate binaries for recursive calls,
a closure that parks and a spawned child sharing a slice. The compiled
binary traps plan lookup and the interpreter's instruction and value
dispatchers. Agreement on this test does not establish parity for
all scenarios or for diagnostics and native replay.

## Running benchmarks

Wrap a top-level benchmark in [RunBenchmark](../../boundary_benchmark.go).
Keep sub-benchmarks inside the callback. Compile once before the loop
to measure repeated searches. This example uses the race package.

```go
func BenchmarkPageHits(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m, err := schedtest.Compile(PageHits)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			m.Search(b, schedtest.Options{})
		}
	})
}
```

The compiled child runs Go's benchmark harness. It handles `b.Loop`,
`b.N`, sub-benchmark filters, `-benchtime`, `-count`, `-cpu`,
`-benchmem` and custom metrics. If you use `b.N`, call `b.ResetTimer()`
after setup. Go can call the callback repeatedly during calibration.
Compilation and child startup are outside the measured interval.

The parent forwards the child's result lines, then skips its own
measurement. Verbose and JSON output show that skip even when the
child succeeds. A missing child, incomplete run or failed benchmark
fails the parent. Profile flags on `go test` measure the launcher.
Use [schedtest profile](../replay.md#profile-a-search) for CPU profiles
that include the child. For memory profiles of the search, run the
compiled binary directly using the [research harness](baseline.md#repeating-measurements).

## Declaring source variants

Use [RunTestWithVariants](../../boundary.go) to run several versions of
a setup in one test. Declare the configurations before the callback.
Choose one inside the callback with `cfg.Check`, `cfg.Compile` or
`CompileCaseWithConfig`. The unmodified setup is always available.

```go
package example

import (
	"testing"

	st "github.com/loov/schedtest"
)

func width() int { return 2 }
func wide() int  { return 4 }

func choose(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) { a.Choose("slot", width()) })
}

func TestWidths(t *testing.T) {
	cfg := st.ModelConfig{
		Replace: map[string]string{"example.width": st.Replacement(wide)},
	}
	st.RunTestWithVariants(t, []st.ModelConfig{cfg}, func(t *testing.T) {
		if got := st.Check(t, choose, st.Options{}); got.Runs != 2 {
			t.Fatal(got)
		}
		cfg.Mode = st.ModelCompare
		if got := cfg.Check(t, choose, st.Options{}); got.Runs != 4 {
			t.Fatal(got)
		}
	})
}
```

The parent and child both construct the configurations. A changed set
fails before the callback starts. Order and duplicate entries do not
matter. Each combination of `Overlay`, `Replace`, `Reject`, `Yield`,
`Sentinels`, `FreshGlobals`, `Pools` and `SharedMemory` selects a layout. All three model modes
can use it. A request for an undeclared combination fails at compilation.
The callback runs once.

* `Overlay` maps existing source paths to file contents. Relative paths
  start at the scenario package. Use the same relative or absolute
  spelling for declaration and use. The key cleans each path and
  keeps relative paths distinct from absolute paths. Edits affect
  only modeled code. A Go
  call in the callback still uses the original package. A package-wide
  Go overlay changes that host call too. See the [comparison
  test](../../research_variants_test.go).
* [Source binding](../../boundary_variant_build.go) follows a named
  setup that moves within an edited file. An anonymous setup can move
  with its package function, method or named package variable.
  The compiler resolves the original declaration, matches the offset
  within it and checks the surrounding declaration byte for byte.
  An edit inside the [setup body](../../internal/ssac/testdata/variants/checked.go)
  is allowed. Moving the setup to another variable or inheriting a
  method from an embedded type changes the declaration and fails
  [binding](../../boundary_cache_test.go). Use a named setup for
  edits elsewhere in the enclosing declaration. When
  contract rewriting reparses a file, the check uses the rewritten
  bytes that the new offsets address.
  A [named case input](../../internal/ssac/testdata/variants/input_test.go)
  can cross an overlay when both package scopes identify the same
  declaration and the type arguments and underlying types match.
  Ordinary and linear cases check pointer shape, field order, array
  lengths, embedding and struct tags. Nested fields can use package
  types from other imports. An alias for `image.Point` matches
  `image.Point`, while a local `Point` with the same fields changes
  the declaration. This distinction also applies to a generic argument
  unused by the fields. The constructor still checks which fields it
  can copy.
* `Replace` can redirect direct calls and known local value methods
  to local functions with matching signatures. A replacement for a
  method takes the receiver first. Each call resolves its original
  target once. Managed frames also support calls through function values.
* `Reject` stops a path when an actor reaches a named direct call.
  The failure includes its source location even if the caller uses
  the result. `Yield` replaces a direct call with no results with one
  scheduling point labeled `yield`, like `runtime.Gosched`. Both
  evaluate their arguments first. These [tests](../../internal/ssac/testdata/variants/control_test.go)
  check the choices and failure in a loop and a generic helper.
* `Sentinels` declares error globals for identity comparisons. The
  [compiler](../../internal/ssac/sentinel.go) can resolve direct
  equality and `errors.Is` for known nil interfaces, fresh string
  errors and aliases, including `os` and `io/fs` aliases. Two calls
  to `errors.New` with the same text still give different identities.
  Unknown values and user methods need more information. A
  sentinel-only configuration [reuses the ordinary machine](../../research_variants_test.go)
  when analysis proves the setup never consults those declarations.
* `FreshGlobals` runs package initializers in fresh storage before setup.
  `Pools` names the factory for each modeled pool. Declare each factory
  selection once. The [initializer tests](../../internal/ssac/testdata/initializers/initial_test.go)
  switch reuse policies within one child and check isolation from host globals.
* Native replay cannot apply source overlays. Use compiled replay for
  edited sources.

The [fixture](../../internal/ssac/testdata/variants/setup_test.go)
runs parallel table rows, combines a replacement and a file edit,
and compares direct and indirect calls before and after replacement.

## Passing case inputs

Use `CheckCases` inside the boundary to run a table of inputs with
one compiled setup. Each subtest gets fresh state. For a single input
use `CheckCase`, or build a machine with `CompileCase` to explore that
input repeatedly.

An [actor or group name](../../internal/ssac/testdata/caseinput/labels_test.go)
can come from the case input. Each registration keeps the name it saw.
A later case cannot change the earlier machine's script or replay sites.
An empty name for the second actor becomes `actor1`. An empty group
name gives its members names such as `[0]` and `[1]`.

```go
package counter_test

import (
	"strconv"
	"testing"

	st "github.com/loov/schedtest"
)

func TestChoices(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		st.CheckCases(t, []int{1, 2, 4}, strconv.Itoa, func(s *st.Scenario, n int) {
			workers := 1
			if n > 2 {
				workers = 2
			}
			s.Group("pick", workers, func(a *st.Actor) {
				if a.Choose("index", n) >= n {
					panic("index out of range")
				}
			})
		}, st.Options{})
	})
}
```

The [case binder](../../internal/ssac/case.go) accepts booleans,
integers, strings, fixed arrays of those scalars and local structs
with supported fields. Test-local structs and instantiated structs
can use their underlying representation. A named scalar input keeps
its Go type for replay and uses the scalar kind in the machine.
Arrays of records require constant row indices. One pointer to a
supported value also works. The
machine copies the pointee at compilation. Actors sharing that
pointer see each other's writes, and the caller keeps the original
value. A direct `Invariant() bool` method on a pointer receiver runs
before explicit scenario checks. Its failure points to the method.

For [nested arrays](../../internal/ssac/testdata/boundary/array_test.go),
each innermost row has its own snapshot slot. A saved pointer or slice
still refers to the same row after a pause. With a `[2][3]int` input,
an actor can use `g[a.Choose("row", 2)][1]` or `g[a.Index()][1]`.
Actor indices include earlier groups. The compiler checks that every
possible row is in bounds and includes those rows in the access mask.
Earlier dimensions still need constant indices, as in
`cube[1][a.Index()][i]`.
Dimensions must be positive. The compiler limits each array to
65,536 scalar elements in total and the layout to 1,024 shared
fields when allocating rows.

The machine constructor evaluates [scalar setup expressions](setup.md#using-case-inputs)
and branches for each input. A branch can initialize fields or choose
a count. Its paths must rejoin before registering actors or allocating
storage. The count in `a.Choose("index", n)` can also change during
the search. The actor records it when it pauses.

An input can set the [channel capacity](channels.md#channel-capacity-from-a-case-input)
at `make`. Use a value from 0 to 64. The constructor checks the
original integer before narrowing it and reports the source line for
an invalid capacity. A later assignment to the input leaves the
channel size unchanged.

The last actor registration can be a group sized by the input.
Its size must be positive and the total actor count must fit in 64,
including any earlier actors. For example, after one `s.Go`, the group
can have 1 through 63 workers. `CompileCase` returns an error at the
group's source line for an invalid count. The snapshot reserves all
64 slots even for small inputs. Lane declarations require fixed groups.

Managed frames support [input-dependent loops and actor counts](../../internal/ssac/testdata/boundary/setup_test.go)
and [reassignment of a captured case pointer](../../internal/ssac/testdata/boundary/cases_test.go).
The input itself still cannot contain slices or maps.

## Which code runs twice?

[RunTest](../../boundary.go) delegates one top-level test. The original
process runs that test up to the boundary and waits for the child.
The child enters the same test and runs the callback. Ordinary tests
run only in the original process. A package with no selected RunTest
pays no extra build cost.

| Code | Where it runs |
| --- | --- |
| Package initialization and TestMain | Parent and each child |
| Selected test outside the callback | Parent and its child |
| Callback, including t.Cleanup and t.Run inside it | Selected child only |
| Repeated searches, observers and trace callbacks | Same child as their caller |

Use one boundary per top-level test. Keep external effects inside it.
A database created before the boundary would be opened in both
processes. Changes to globals in one child do not carry over to another
test. A custom TestMain must let the selected test run in the child.
The parent checks both its exit status and a completion record written
after callback cleanup. Missing tests and masked cleanup failures are
errors. A child skip becomes a parent skip.

## Building and binding

The [builder](../../boundary_build.go) loads the active package and
external test files and discovers scenario declarations and literals
from SSA. It does this without executing the tests. Each supported
scenario gets its own declarations in a temporary Go overlay. Rejected
setups keep their diagnostics, so an unsupported map in one scenario
does not prevent running a different scenario in the same package.

The [mutation test](../../internal/ssac/testdata/fixed/mutations.txt)
wraps the existing table with `st.RunTest(t, TestMutations)`. Each of
its five subtests selects a different setup at runtime. The
[integration test](../../boundary_test.go) disables both older runners
in both builds. This also checks that unrelated machines in the same
overlay still compile after the builder prefixes their declarations.

The builder gives generated imports and declarations fresh names
while preserving the package's own type names in case inputs and
formatting arguments. The [name tests](../../internal/ssac/testdata/boundary/formatnames/names_test.go)
check the types reported by `%T` and the number of choices derived
from each input when names such as `fmt` and `wordSSA` overlap.

The first selected boundary looks for a compiled test binary. On a
miss it runs `go test -c` with that overlay and the private
`schedtest_ssa` build tag. Concurrent callers in one process wait for
the same binary when their declared sets agree. The parent keeps
one executable per distinct set until the package process exits
and gives each selected test a temporary copy and a child process. On Unix a concurrent fork can briefly hold the copy open for
writing. The [launcher](../../internal/proctree/binary_unix.go) retries
a busy executable only if the child has yet to start. Cancellation
ends the wait. Once started, a failing child reports its own result.

[Registration](../../boundary_child.go) uses the source file and line.
Keep each scenario on its own line. The child recognizes absolute and
trimmed package paths. It refuses ambiguous or missing sites. A normal
search uses the emitted typed machine. Compile also provides stable
ModelState identifiers for manual steps, checkpoints and searches
with replaced callbacks. The ID table belongs to that machine and
can grow as those operations discover states. A compact search can
start from another saved ID and run replaced or cleared `Check` and
`Terminal` callbacks. The journal still holds the typed snapshot.
A replacement callback receives a stable ID before rollback. Declare
groups with `Interchangeable` before editing the machine so both views
capture the same offers and entry checks. Other edits disable the
generated compact mutation path.

[Storage accounting](../../internal/ssac/testdata/boundary/storage_test.go)
and `MaxBytes` use the same ID table as manual stepping. Optimized
machines with snapshots up to 128 bytes count two copies of each
snapshot, one in the slice and one as a map key, plus the ID.
[Larger snapshots](../../boundary_ids.go) occupy one slot in paged
storage plus a four-byte fingerprint and four-byte ID in the index.
Hash collisions always compare the full snapshot. The estimate
excludes spare capacity, map overhead and string backing storage.
A normal typed search leaves only the initial entry in this table.
Its [visited set](../../visited.go) uses separate pages for wide
snapshots when the search has no usable size hint. The pages go
away after the search. A later search can reserve a flat table
from the previous state count within the workspace budget.

[Entry reduction](../../internal/ssac/entry.go) can move an actor's
first step to the front when that step just parks at a plain mutex
acquisition or a choice with a constant count. The proof requires
the gate to be the first instruction and the entry to have no reads
or writes. It excludes checks, channels, shared lanes and moving
roots. When the proof is unavailable or a caller changes a relevant
callback or the initial state, the search explores all starts.

## Progress, coverage and scripts

[Progress checks](../../research_progress_test.go) use the same
read-only operations as invariants. Eventually accepts one condition.
LeadsTo keeps each trigger and response in registration order. Progress
searches need the full graph. An edit to a callback inside the public
Responses slice also switches the search to the ID view.

[Scripts](../../research_script_test.go) can use Run, Through, Expect
and Until with registered actors and named conditions. A Through step
skips the actor's entry even if the labels match. ActorID looks up
group members by index and excludes inactive slots. Predicate and
Cover share a namespace of unique nonempty constant names. Cover
also registers a search goal. The tests replay each reduced witness
on the typed machine and on a machine with a replaced callback.
Dynamic actors and timers remain outside this path.

[Named choices](../../internal/ssac/testdata/progress/names_test.go)
accept a private, full slice literal with 1 to 256 constant string
options. The compiler checks that the array and its slice have no
other uses. A script resolves a name at the actor's suspended call.
Two calls can use the same label with different option orders. A
missing or ambiguous name fails resolution. Numeric schedules retain
their variant numbers.

[Dynamic tables](../../internal/ssac/testdata/progress/options_test.go)
use the saved slice at the pause. The length must stay between one
and 256 and the backing must have a fixed location. Tests cover
writes through aliases, subslices, multiple lengths, generic helpers
and both frame layouts. A [private array copy](../../internal/ssac/testdata/progress/array_options_test.go)
preserves the source value through a pause before assignment.
The original TestNamedScript also needs setup branches, dynamic
actors and timers.

Failure replay [compares source values](../../internal/ssac/changes.go)
when all shared fields map to scalar variables and scalar arrays.
Loop iterations with the same variable name get distinct slot suffixes.
Mixed layouts and packed lanes still lack this mapping.

The [package study](../../research_package_test.go) builds the
internal/modeltest sites together, including diagnostics for rejected
setups. With Go 1.27.5 on linux/amd64, the binary containing 1,315
registrations at `79ab400d` took 139,668,974 bytes. Thirteen tests passed
with both interpreter entry points and plan lookup trapped. These
exercise channels, progress, scripts, failure reports and deliberate
rejections. The [inventory](../../research_inventory_test.go) requires
a successful test event for each selection. Missing tests, skips and
failures have separate outcomes. The binary size includes test code,
diagnostics and the traps. It illustrates the
cost of linking every supported setup for a package even if only one
test runs.

At `25b91a71`, the binary with 1,315 registrations took 142,212,351
bytes. The expanded selection runs 43 invocations including individual
mutation and dependency subtests, concurrent searches, case inputs
and [channel wait histories](channels.md#causes-and-waits). Of these,
25 check ordinary success, 16 check a violation and two check
rejection. All must pass their original assertions. A parent test
that ran without the requested subtest cannot satisfy the inventory.

At `0b8015fa`, the same 1,315 registrations took 142,325,620 bytes.
All 79 selected invocations passed with both earlier runners disabled.
Of these, 44 check ordinary success, 27 check a violation and eight
check rejection. The [seeded searches](../../internal/modeltest/seeded_test.go)
use three seeds with and without coverage. They serialize and restore
the checkpoint after each successful path, compare the whole search
order with an uninterrupted search and replay the failing schedule
in native Go. These options change the search within one binary.
The model configuration still uses its default values.

At `2690aa32`, the binary with 1,315 registrations took 142,737,976
bytes. All 84 guarded invocations passed. Of these, 44 check ordinary
success, 31 check violations and nine check rejection. The five new
invocations cover replay of an invariant, a script, an implicit case
invariant, an actor assertion with a copied input and refusal to
project a stuttering path.

At `3a745000`, the same 1,315 registrations took 142,754,573 bytes.
All 86 selected invocations passed with both earlier runners disabled.
There were 44 ordinary successes, 33 expected violations and nine
expected rejections. [TestNativeAliasPanic](../../internal/modeltest/native_shadow_test.go)
and [TestReplayNativePanicText](../../internal/modeltest/progress_test.go)
exercise the new panic comparison.

At `86bf35ee`, the guarded package passed 88 invocations. The two
new selections run the default rows of [TestScriptEntryLabel](../../internal/modeltest/script_test.go)
and [TestSharedMemory](../../internal/modeltest/memory_test.go). The
first resolves a named choice when the actor and both pauses share
a label. The second completes both increments.

The separate `configurations.json` inventory runs seven selections
in a reference binary. The same script resolves to `0,0,0.1` under
the default, reference and comparison modes. Scheduling individual
memory accesses exposes a lost increment in both optimized and
reference modes. Protecting the increments with a mutex passes in
comparison mode.

At `dc3d6adf` the guarded binary passed 89 invocations, including
the reference row of TestScriptEntryLabel. The two rows of that
test use one registration. At `4f22db10` the comparison row brought the
total to 90. At `d5020848` the total reached 93. The [three recovery
tests](../../internal/modeltest/recover_test.go) cover a callback
that panics while holding a lock, a deferred acquisition that can
park before recovery, and a bounds error that escapes after the
recovering helper has returned. All three use the original tests
with both old runners disabled.

At `62e0adbe` all 106 guarded invocations passed, including 55
successes, 39 expected violations and 12 expected rejections. All
seven reference selections kept their original results. The binary
took 167,651,355 bytes with 1,335 registrations, including 20 shared
memory variants. Each [registration file](../../boundary_build.go)
uses a name like `zz_schedtest_machine386_test.go`. Go would treat
a bare `_386` suffix as an architecture constraint and silently omit
that setup on amd64. The [selection test](../../boundary_build_test.go)
checks the filenames on amd64 and 386.

With the compiler at `98da3338` and selections at `de8be9cf`, the
guarded run passed 113 invocations. There were 60 successes, 39
expected violations, 13 expected rejections and one instruction
limit. The seven reference selections retained their results.
The binary took 173,778,615 bytes for 1,335 registrations. The new
checks cover paired worker writes, a mutex loop, the fast loop limit,
Once dependencies and zero or in-use synchronization fields.

At `7426c186` the run passed 118 invocations. It recorded 65 successes,
39 expected violations, 13 expected rejections and one instruction
limit. All seven reference selections retained their results. The
binary took 178,188,441 bytes for 1,337 registrations. The five added
checks cover generic case binding, synchronization and three map
iteration tests.

The [word operation tests](../../internal/ssac/testdata/variants/bits_test.go)
add a platform integer check and TestYield to both runs. TestYield
checks four steps by default and three with the retry helper replaced
by one yield. The guarded binary passed 120 selections, including
67 successes, 39 expected violations, 13 expected rejections and one
instruction limit. All nine reference selections passed.

Adding TestFSSentinelAliases brought the totals to 121 guarded
selections and ten reference checks. Its configuration names both
exports of each filesystem error. The test checks five pairs of
aliases and distinguishes a missing file from an existing file.
Emitting another copy of each unaffected machine increased the test
binary to 308,458,354 bytes. Reusing the ordinary registrations
reduced it to 183,375,272 bytes with the same selections and results.

TestImportedSentinel appends declarations to the source file that
contains its four anonymous setups. Registering those setups under
the test’s own edit brought the totals to 122 guarded selections and
eleven reference checks. The host test still reads the original file.

The [logical clock](../../research_clock_test.go) added nine original
selections. TestEntryClock finds the expected violation when the
reader starts late. Four TestGoBehavior cases check arithmetic
around the zero time, the current time and a model limit. A fifth
stops a timer and a ticker with the longest duration. TestTimeArithmetic
and TestLastClock check duration units and differences at the end of
the clock. TestModeledConversion accepts a time alias and rejects two
conversions that would expose the underlying representation.

The [parked reader](../../internal/modeltest/sync_test.go) uses the case
input as an actor name. Its four operations run with three verified
reductions. The two [load-then-close tests](../../internal/modeltest/litmus_test.go)
find the expected late start. All 134 guarded selections matched at
`2db38bae`, including 42 violations, 13 rejections and two model limits.
The binary had 1,383 registrations and occupied 236,813,448 bytes.
The reference run checked 13 selections.

At `2c5ea87f` the [package study](../../research_package_test.go)
passed **146 guarded selections**. The total includes 79 passes,
52 expected violations, 13 expected rejections and two model limits.
All 25 selections repeated in the reference package agreed. The
ordinary overlay used 1,414 registration files before adding source
variants. The final test binary occupied 262,443,011 bytes.

Those fixed-layout comparisons include 14 of the 46 setups in
[`TestLitmus`](../../internal/modeltest/litmus_test.go). Two test
waiting readers and writers. The other twelve require a specific
failure, including lost notifications and operations before a channel
close. Each test selects its memory settings and exercises the
default search, partial order, dynamic order, DPOR and automatic
selection. The [managed frame survey](results.md#managed-frame-coverage) now runs
all 46 setups in one guarded test.

The [predicate checks](../../internal/ssac/testdata/progress/readonly_test.go)
report a captured scalar write or a condition operation when evaluation
reaches it. A script can leave the predicate unused or follow a read-only
branch. TestScriptRejectsInvalidPredicates also checks duplicate names
during compilation.

### Shared memory

Inside `RunTest`, pass `st.ModelConfig{SharedMemory: true}` to
`Compile`, `Check` or `CompileCaseWithConfig`. [Scalar, array and record
inputs](../../internal/ssac/testdata/indexmem/case.go) can initialize
shared cells. Capturing a pointer to a copied case adds a read of
the pointer variable before the target access. All three model modes
can use this option. The [builder](../../boundary_build.go) checks the
shared setup even if it needs no additional pauses. It registers
the same factory for both modes when the two complete generated files
are identical. A distinct layout can keep additional registers across
memory operations or record synchronization history. A missing variant
returns a source diagnostic.

The [compiler](../../internal/ssac/memory.go) parks before reading
or writing a captured scalar, including one passed to a helper by
address. A paused store keeps its evaluated operand. Local stack
accesses stay in the current step. Reading or assigning a captured
slice header and accessing an element introduce separate pauses.
A [runtime index](../../internal/ssac/testdata/indexmem/program.go)
can select an element in a scalar array or slice. The paused store
keeps the original address even if a peer changes the index,
reslices the variable or replaces its backing array. Replay uses
the saved backing and offset to identify conflicting writes.
A [captured map](maps.md#capacity-and-dependencies)
also pauses on the variable load. An actor can use mutex, reader-writer
lock and wait group operations. Movable backings and native replay of
implicit memory steps remain open.

A [captured Locker](../../internal/ssac/testdata/rwmutex/program.go)
can refer to a mutex, the writer side of an RWMutex or its RLocker.
A helper or deferred unlock uses the same slot. A shared read of
the interface still takes a step. With either scheduling mode, a
[condition](../../internal/ssac/testdata/mutex/condition.go) using an
RWMutex locker wakes before it reacquires the lock. A writer can
announce itself during that interval. A competing try-lock can
observe a wait on a plain mutex. Changing the locker or combining a
try-lock with an RWMutex condition remains unsupported.

[Channel variables](../../internal/ssac/testdata/selectcase/shared.go)
and captured setup callbacks have their own read steps. A plain read
can precede a close in one ordinary step. With shared memory the
close gives other actors another chance to run after the read.
The callback test compares all 406 schedules. A direct `Fatal` or
`Fatalf` also preserves each write to its private variadic arguments.

The [graph tests](../../research_memory_test.go) compare every prefix
of [lostUpdate and TestProtectedMemory](../../internal/modeltest/memory_test.go).
Two writers lose an increment on 84 of 140 schedules. Both store the
same value, so replay uses the access at the saved program counter
to identify the overwritten read. Two [overlapping slices](../../internal/ssac/testdata/boundary/memory_test.go)
identify the same element by backing array and absolute offset.
Replay also records synchronization edges from mutex releases and
wait group completions so the causal history includes those steps.
The mutex-protected increments match over 50 states, 68 steps and
20 exhaustive schedules.

```sh
go test -count=1 -run '^TestStudy(SharedMemory.*|ProtectedMemory|Lockers|SharedConditions|SharedTryLock|TryLockHistory|SharedChannels|AssertionWrites)$' .
```

### Reference mode

Inside `RunTest`, use `st.ModelConfig{Mode: st.ModelReference}` with
`Compile`, `Check` or `CompileCaseWithConfig`. This also works with [shared memory](#shared-memory) and runtime limits.
The [compiled view](../../boundary_child.go) saves a new
snapshot and returns a fresh ID on every resume. A search keeps
both suffixes even if two choices lead to the same typed value.
Storage counts one snapshot per ID. The optimized mode also counts
the map key and ID it uses to merge equal snapshots.

The [reference tests](../../internal/ssac/testdata/boundary/reference_test.go)
exercise duplicate prefixes, state accounting, named choices, native
replay, case input isolation and switching modes between calls.
Reference searches reject verification of merged states and
reductions that need access masks. They still use the original
history and replay callbacks until the caller edits the machine.

### Comparison mode

`st.ModelConfig{Mode: st.ModelCompare}` checks each full-copy prefix
against an [independent store](../../boundary_compare.go). The peer
interns exact typed values. It resumes a copy using `ApplyTracked`,
audits the declared writes and array touches, and rolls the journal
back to the preceding value. The search compares the saved successor
with the ordinary `Resume` result, including available choices and
check outcomes. Each new prefix gets a fresh ID even on a revisit.
Storage accounting includes both stores and the prefix-to-peer IDs.

The [tests](../../boundary_compare_test.go) inject nine disagreements,
including a missing array touch and a rollback that restores the wrong
field. They also resume from the same prefix concurrently. This mode
has the same search restrictions as reference mode. Both paths use
the generated actor code, so a wrong result common to both can still
pass. Keep comparing the compiled traces with independent Go and model
runs during migration.

### Diagnostics and history

For fixed layouts, [change reporting](../../internal/ssac/changes.go)
follows named allocations and pointer inputs through nested structures,
arrays of records and scalar arrays. A mutex in a record can share the
report with the protected values. For example, the [counter](../../README.md)
shows `c.n` and `done` in the same step. Layouts with unsupported slots
or packed lanes still lack these source names.

The original TestWaitReason checks [outstanding WaitGroup counts](waitgroups.md).
TestChannelHistory checks the expression at a receive. The overlay
reads source text at build time using the physical position, keeping
the logical file and line for the report.

[History during replay](../../internal/ssac/testdata/boundary/history_test.go)
also works for storage and checkpoint searches that use state IDs.
Verification resolves history before wrapping Check and Terminal to
record visited states. Changing the initial state, Offer or Resume
invalidates the generated history. A caller-supplied History still runs.

For an implicit operation without a typed history callback, the final
failure replay binds a private set of managed frames. It records locks,
condition waits and wakeups, including a channel handoff after a wake.
A successful typed search never builds this history.

```sh
out=$(mktemp -d)
SCHEDTEST_STUDY_INVENTORY="$out" SCHEDTEST_STUDY_PACKAGE=1 \
  go test -timeout 20m -count=1 -v \
  -run '^TestStudy(FixedPackage|ModelConfigurations)$' .
```

## When does go test rebuild?

The [binary cache](../../boundary_cache.go) keeps one successful build
per package directory and set of source variants. A different test
filter can reuse that binary.
Each invocation still runs the selected callback unless Go reuses the
whole test result. Use `go test -count=1 -v .` to run the test again
and see whether schedtest builds or reuses the binary.

The [input check](../../internal/gosource/testinputs.go) asks
`go list -test -deps -export` for Go build IDs with and without the
private tag. It includes the source directories, module information,
build settings and overlay mappings. An edit in a dependency or in
a file selected only by the child can force a rebuild. A new build
replaces the previous entry only if a second check sees the same
inputs. Concurrent processes can both build on a miss.

The CLI stages native wrappers in a fresh directory for each command.
For these overlays the key uses the logical names and build IDs in
both graphs. A replay can reuse the binary when only the staging
directory or wrappers outside this package's dependencies changed.
The build and Go test log still use the real overlay paths.

A relative edit can target a file in a dependency that declares the
setup. The [cache](../../internal/gosource/testinputs.go) requires a
unique directory in the analysis graph for the selected filename.
An ambiguous or unresolved root skips the disk cache. The builder
still checks the variant separately in each package.

A model overlay can introduce imports outside both host graphs.
For each such variant, the builder also checks the edited graph's
build IDs. It discards the temporary overlay after listing and skips
binary reuse if the graph is incomplete. The [cache test](../../boundary_cache_test.go)
edits a dependency used only by the modeled code.

By default, the cache lives under `schedtest/ssa-v1` in the user cache
directory. Set `SCHEDTEST_SSA_CACHE` to an absolute directory to put
`ssa-v1` there, or to `off` to disable reuse across processes. Use a
trusted private directory because it holds executables. The checksum
detects damage. Anyone who can replace an entry can also replace its
checksum. An unavailable cache or a damaged entry falls back to a
fresh build. To reclaim the space, delete the `ssa-v1` directory.
`go clean -cache` manages Go's own cache separately.

Go caches the parent's test result. The [input tracker](../../boundary_inputs.go)
uses the child test log to repeat file and environment observations
in the parent. Without this step, changing a variable read only inside
the callback could reuse a stale pass. This relies on Go's internal
test log format. An unrecognized log causes a test failure.

## Native replay

[`ReplayNative`](../../boundary_native_child.go) can replay a compiled
invariant failure, a single actor assertion, a constant actor panic
or an unmet `Eventually` condition at termination. It first runs the
schedule on the original compiled machine. The cause and every step
must agree with the failure before any Go actor starts. The native
run then checks actor, label and variant at every step. Each run
gets a fresh copy of the original case input. Editing the machine
disables this projection.

For [constant panics](../../internal/ssac/testdata/boundary/native_panic_test.go),
the generated registration records the typed operand. Native replay
checks the origin and compares the recovered value including its Go
type. Two distinct types can print the same message. The operand
can be a boolean, string or integer. Aliases and method-free,
nongeneric types declared at package scope in the test package work.
For a constant nil interface, the registration records a separate
flag. Replay requires a non-nil `*runtime.PanicNilError` from the
actor. A typed nil pointer can print the same message. The
[setting test](../../internal/ssac/testdata/boundary/panicnil_test.go)
changes `GODEBUG` after compilation and checks that compilation,
search and replay reject `panicnil=1` until the setting is restored.
When several panic sites or runtime faults are possible, the compiled
full-copy replay identifies the payload on the failing path. It can
compare dynamic scalar values and generic instantiations. It refuses
an ambiguous local type before starting a native actor.

A [full-copy replay](../../native.go) also checks implicit steps and
declared variants. A deterministic atomic operation within an actor's
turn can disappear from the native schedule. An actor switch at an
implicit step, a nondeterministic select or a cut inside a native turn
must stop projection. The reference result remains available for
diagnosis. Native Go cannot apply source overlays.

The faster [source check](../../boundary_native.go) permits actor entry,
`Step`, `Choose`, `ChooseNamed`, group indices and direct calls to
checked helpers in the same package, including direct calls to
local generic instantiations. It checks branches in reverse postorder
so an acyclic join can target a block with a smaller SSA index. It
rejects implicit blocking operations, deferred cleanup, globals,
loops, recursion and indirect calls. Stuttering and progress cycles have no
finite native witness. Multiple assertion sites and assertions mixed
with invariants still need unambiguous failure identity. The
[boundary tests](../../internal/ssac/testdata/boundary/native_test.go)
also exercise stale inputs, invalid routes and a helper that hides
a lock.

## Compiled-only builds

The `schedtest_ssa` child now excludes the register dispatcher and SSA
instruction evaluator at build time. It ignores registrations for old
plans, register blocks and regions. The host can opt into these same
restrictions to locate calls that still depend on a legacy runner.

```sh
go test -tags schedtest_compiledonly -count=1 -timeout 2h ./...
```

This is a migration check. A direct model call in the host fails with
a request to put it inside `RunTest` or `RunBenchmark`. The tag does
not supply compiled sites by itself. A separate `go test` started by
a test can still build a reference binary with its own flags. Keep the
[split audit](results.md#declaring-the-variants-used-by-a-test) for
comparisons with independent reference runs.

The [root tests](../../boundary_root_test.go) and
[model tests](../../internal/modeltest/boundary_test.go) each use one
package build in `TestMain` during the audit. For the root tests the
compiler emits registrations in `schedtest_test` so they can import
`schedtest` without creating a cycle. Managed frames bind the private
types and functions in the host. The children receive the original
testing arguments, including filters, and run the ordinary Go tests.
Each edit applies to a setup or to the setup literals inside a given
function. This keeps
unrelated tests out of the build for that edit. Missing declarations
fail at the call site. The audit never runs a reference test to decide
which edits to compile.

For a new source edit, share the input table or generator with the
audit host. Keep outcome checks in the child. For a single
`SourceMutation`, use [Config](../../source_mutation.go) to get the same
absolute overlay key as `Run`. The [mutation test](../../internal/ssac/testdata/variants/setup_test.go)
checks that the unchanged test and the edited model see different
values. Changing a replacement alone reuses the loaded Go package.
Editing source still loads a separate SSA program.

The [CLI](../../cmd/schedtest/run.go) follows the same selection when
`-tags=schedtest_compiledonly` is in `GOFLAGS` or follows `--` on the
command line. It still honors `//schedtest:native`. For example, try
`schedtest explore ./examples/basic -- -tags=schedtest_compiledonly`.

## Moving tests to RunTest

The default outside the boundary is unchanged. Start with one
[top-level test](../../examples/selectcase/selectcase_test.go) and run it
with `go test -run`. Compare its choices and failure against the same
setup with the interpreter. Remove generation directives and the
generated file once all users in the package have moved.

| Existing use | What to do on this branch |
| --- | --- |
| `Check` and `CheckCase` | Keep the call inside `RunTest`. [Compiled dispatch](../../check.go) takes precedence over registered plans. |
| `Compile` and `CompileCase` | Move the call and every use of its returned machine into the callback. A live machine cannot cross the process boundary. |
| `Both` | Change subtest filters and saved test paths from `/interpreted` to `/model`. For example, use `go test -run '^TestCases$/^model$'`. The `native` subtest runs Go. The `model` subtest uses compiled SSA inside the callback and the interpreter outside it. |
| Generated constructors and `RegisterPlan` | Use `Compile` and register observable conditions with `Scenario.Predicate`. [The race example](../../examples/race/race_test.go) uses `LookupPredicate` to read saved states during search. [The histogram](../../examples/indexed/indexed_test.go) uses a setup helper for a different initial state. |
| Generated state encoders and native wrappers | [Use State.Add and Actor.Enter](../goroutines.md#moving-native-helpers-off-schedgen) in ordinary Go tests. Include arguments, receiver identity and live locals when pruning. |
| `Replay` and `Plan.Replay` | These still require generated actors. Use `Test` for native exploration or [`ReplayNative`](#native-replay) for supported failures. Neither preserves a plan's step numbers. |
| `Interpret` | Set this outside the callback for differential tests. The compiled child rejects it. |
| `ModelReference` and `ModelCompare` | Select either with `ModelConfig.Mode`. They check state storage and rollback using the same actor code, so both can miss an error in the emitted operations. |
| CLI `-compiled` and `-overlay` | Remove `-compiled`. `RunTest` builds its own child. The CLI no longer generates plans. `-overlay=false` disables [native gates](../goroutines.md#schedule-native-calls-with-an-overlay) and permits saved plans. For old generation diagnostics use `schedgen -explain`. |
| Saved failure files | [Re-record old or unmarked schedules](../replay.md#saved-schedule-compatibility). A model record can move between interpreted and compiled tests with the same scheduling mode. Ordinary and shared-memory choices differ. |

## Scope of the prototype

* `Check`, `Compile`, `CompileLinear` and their case variants support
  local setups that pass model analysis and binding. The builder
  also finds [named setups and function literals](../../boundary_imports.go)
  in same-module dependencies loaded from source. These use managed
  frames and the dependency's ordinary Go files. Both builds with and
  without `-trimpath` keep the package in the lookup key. The model
  must be able to reconstruct any captures from those files. For
  example, a factory can return a closed setup, but a testing handle
  supplied only by the importing package has no visible initializer.
  Undeclared runtime edits and explicit `Interpret` requests remain
  outside the boundary. Use [declared variants](#declaring-source-variants)
  for changes to the call graph.
* The [fixed specialization](results.md#how-many-setups-can-use-typed-snapshots)
  has separate limits on native projection, diagnostic history and
  reductions. Check these capabilities before migrating a test that
  inspects a failure or a particular search optimization.
* The parent narrows each matching `-run` alternative, forwards
  `-skip`, package flags and positional arguments, and controls
  repetition and CPU selection. Output from the child appears under
  its parent test. Child subtests do not have separate parent JSON
  events.
* Build tags, race instrumentation, trimmed paths and absolute
  overlays in GOFLAGS have focused tests. The running binary cannot
  reconstruct every flag supplied to the original go command. In
  particular, direct source overlays and linker overrides can change
  the code seen by the child. Use the same on-disk source for both
  builds. The Go toolchain and source tree must be available.
* Coverage and profiling flags on plain `go test` apply to the parent.
  A debugger attached to the parent needs to follow the child.
  The CLI [combines CPU profiles](../../cmd/schedtest/profile_test.go)
  and [checks failure reports, replay and minimization](../../cmd/schedtest/boundary_test.go)
  with native and compiled tests in the same package.

The [integration tests](../../boundary_test.go) include an external
package built with traps at plan lookup and both interpreter entry
points. They exercise nested selection, parallel tests, repeated
searches, modified observers, panic propagation and cache invalidation.

```sh
go test -count=1 -run '^Test(BoundaryCache|RunTest|ChildFilter|FixedCaseSSA)' .
GOFLAGS=-race go test -timeout 15m -count=1 -run '^Test(BoundaryCache|RunTest|ChildFilter|FixedCaseSSA)' .
go test -trimpath -tags=boundarytag ./internal/ssac/testdata/boundary/...
```

## Whole command timing

The [PageHits fixture](../../internal/ssac/testdata/boundary/batch/batch_test.go)
uses the same Compile and Explore calls under both tests. TestBoundary
puts the search inside RunTest. Each invocation compiles one machine
and searches it the requested number of times. Every search must
visit 1,120 states and execute 2,804 steps in 1,688 paths.

Median wall time includes the outer go command, test startup, source
analysis, child build and execution where applicable. These are warm
build cache measurements with test-result caching disabled.

### Reusing the test binary

On this fixture, the first cache hit saves more time than the miss
costs. For one search, checking and storing the build adds 64.9 ms
to the first invocation. Reuse saves 241.5 ms on the next one.
The entry takes 21.5 MiB on disk.

| Searches per command | TestModel | RunTest off | RunTest miss | RunTest hit |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 181.2 ms | 415.0 ms | 479.9 ms | 173.5 ms |
| 256 | 576.1 ms | 464.1 ms | 530.3 ms | 222.8 ms |

Compared with disabling the binary cache, a hit reduces command time
by 58.19% for one search and 51.98% for 256. A miss adds 15.64% and
14.27% respectively. Compared with TestModel, hits save 4.23% and
61.32%. All six comparisons have p < 0.001 in benchstat with 20
samples per case. These times include the cost of checking both build
graphs on a hit. They do not measure a cold Go build cache.
The [row-buffer study](results.md#building-the-row-buffer-tests)
also measures empty Go caches, repeated tests, a full package and
the cost of loading dependencies that have no usable setups.

The [160 samples](cache-samples.csv) use 33314c16 on linux/amd64,
Go 1.27.5, AMD Ryzen 9 9950X3D2, GOMAXPROCS=8 and GOMEMLIMIT=4GiB.
From the batch fixture directory, pin the commands to CPUs 0–7 and
16–23. Prime one absolute cache directory with TestBoundary. Warm
each case once, then time the commands below with a monotonic clock.
Set `SCHEDTEST_STUDY_BATCH` to 1 and then 256. Reverse the order of
all eight commands on even rounds. Prepare a new empty directory
for each miss before starting the clock. Check the verbose output for
`building compiled tests` or `reusing compiled tests` as appropriate.

```sh
SCHEDTEST_SSA_CACHE="$primed" go test -count=1 -v -run '^TestModel$' .
SCHEDTEST_SSA_CACHE=off go test -count=1 -v -run '^TestBoundary$' .
SCHEDTEST_SSA_CACHE="$empty" go test -count=1 -v -run '^TestBoundary$' .
SCHEDTEST_SSA_CACHE="$primed" go test -count=1 -v -run '^TestBoundary$' .
```

### Before binary reuse

| Searches per command | TestModel | TestBoundary | Difference |
| ---: | ---: | ---: | ---: |
| 1 | 181.3 ms | 413.9 ms | +128.25% |
| 173 | 448.3 ms | 447.4 ms | Inconclusive |
| 256 | 577.0 ms | 464.3 ms | −19.52% |

One search costs an extra 232.6 ms with the boundary. The gap
changes by 345.2 ms across the next 255 searches, about 1.35 ms
saved per additional search. Linear interpolation predicts a crossover
at 173 searches. In a separate run there, benchstat found no significant
difference (p = 0.265). Both endpoint differences have p < 0.001.
These figures describe the original boundary, which requested a
build on every invocation.

The [120 samples](boundary-samples.csv) use the code at dd5ab7fc
on linux/amd64, Go 1.27.5, AMD Ryzen 9 9950X3D2, GOMAXPROCS=8
and GOMEMLIMIT=4GiB. Run from the batch fixture directory with
affinity to CPUs 0–7 and 16–23. Warm both tests once. For 20 rounds
time each of the following commands separately with a monotonic clock.
Reverse the order on even rounds.

```sh
export SCHEDTEST_SSA_CACHE=off
SCHEDTEST_STUDY_BATCH=1 go test -count=1 -run '^TestModel$' .
SCHEDTEST_STUDY_BATCH=1 go test -count=1 -run '^TestBoundary$' .
SCHEDTEST_STUDY_BATCH=256 go test -count=1 -run '^TestModel$' .
SCHEDTEST_STUDY_BATCH=256 go test -count=1 -run '^TestBoundary$' .
```

Repeat the paired comparison separately with 173 searches per command.

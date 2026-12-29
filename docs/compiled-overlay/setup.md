# Bounded setup branches and loops

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [case inputs](boundary.md#passing-case-inputs) for the current rules.

The fixed emitter specializes setup branches and loops with known
inputs. It can also [defer scalar branches](#using-case-inputs) until
the caller supplies a case. The [coverage survey](results.md#how-many-setups-can-use-typed-snapshots)
reached 67 of 997 analyzed setups at this stage. The two additions were
TestConcurrentExplore and TestLoopFieldChanges. The first agrees with
both model modes on all 34,650 schedules. The second fails the same
invariant in either actor order.

## Choosing the initial state

[Setup specialization](../../internal/ssac/setup.go) starts with the
scenario handle. The compiler follows the selected successor of each
branch and reads all incoming phi operands before writing any result.
This matters when two registers swap across a back edge. Integer
operations narrow to their Go type after every operation, including
machine-sized integers on 386. Unknown inputs, unsupported operations
on the selected path, division by zero and invalid array bounds stop
emission with a source location.

Each visit to an allocation or closure creates a fresh identity.
A loop variable declared outside the loop keeps its original address.
[Scalar initializers](../../internal/ssac/capture.go) use the backing
field and absolute offset as a key, so a later setup read through a
different slice sees the last write. Only final values appear in
the generated initializer.

Each registration appends labels in execution order. Consecutive
visits to the same call site share actor code only if the function,
callback targets, captured slots, records and view cells all agree.
Each actor keeps its own frame and global index. No setup loop runs
during search.

The experiment charges visited instructions and copied record fields
against a budget of 65,536. It caps the setup layout at 1,024 fields,
1,024 actors, 1,024 checks and 262,144 storage units. An array or
channel can contribute up to 65,536 elements each. These conservative
limits can reject otherwise valid programs. Configurable model budgets,
general setup calls and input-dependent loop bounds remain open.

## Package variables and operand order

The compiler gives each [package-local scalar](../../internal/ssac/global.go)
a private snapshot field when model analysis proves a constant initial
value or an implicit zero. Setup, actors, helpers and checks all see
the same field, including through an alias. The first read may precede
the first assignment. Composite and imported globals remain unsupported,
as do initial values that depend on arbitrary code in an init function.
The overlay rejects FreshGlobals when it would have to execute the
package initializer.

The [isolation tests](../../internal/ssac/testdata/setupglobal/program_test.go)
run the same compiled test with several inputs. In Conditional the
widths 0, 3 and 0 produce 47, 3 and 47 schedules. Each setup starts
with the declared value. A second test changes a boolean, a string
and a byte in the snapshot. Two searches with compact rollback and
audit leave the host variables unchanged. The
[graph tests](../../compiled_setup_global_test.go) cover early reads,
callbacks, generic helpers and worker rows. The
[branch tests](../../compiled_setup_test.go) check how many actors
register for an implicit false and an explicit true.

A method can update a global without reading its receiver. The
[inliner](../../internal/ssac/returns.go) can omit the allocation of
a private record used only as the receiver of one direct call when
the method never uses that parameter. Arguments still run before
the method body, even if the body ignores them. The
[receiver tests](../../compiled_receiver_test.go) check this order
across a loop and a helper and compare six cases of TestGlobalPrinted
with the model.

Go leaves the timing of some variable reads relative to calls and
receives unspecified. The model and the overlay share an
[instruction order](../../model_operandorder.go) for these expressions.
For example, in `shared*10 + <-done` the reader can park before it
loads shared. When another actor changes shared from 1 to 7 and
sends 2, the overlay used to report 12. Both model modes report 72.
An assignment to a temporary in an earlier statement still preserves
the earlier value.

The [operand tests](../../internal/ssac/testdata/setupglobal/order.go)
exercise captured locals, package variables and generic helpers. If
the model needs to compare an early and a late copy, the fixed
compiler needs proof that the value stays the same. A worker can
supply that proof for an unchanged private record. Other such
operands produce a source diagnostic.

## Registering actors through helpers

The compiler [expands a direct call](../../internal/ssac/setuphelper.go)
to a local setup function when its first argument is the scenario.
It can also expand a local constructor returning one pointer to a
known record. A constructor may allocate a fresh record or return
one of its arguments. Each captured pointer must have one dominating
initializer. The [constructor comparisons](../../internal/ssac/testdata/setuphelper/program.go)
check repeated calls in a loop and two names for the same record.
Nil returns and later pointer assignments fail at compilation.

A helper can branch, loop and call other
setup helpers, including generic functions. Each invocation gets its
own control flow and values. The compiler shares the expansion and
layout budgets across the entire setup. Recursive calls and nesting
beyond 32 levels produce a source diagnostic.

The [control flow tests](../../compiled_helper_flow_test.go) cover
14 schedules across a loop with a skipped iteration, repeated calls
with different addresses and a loop registering symmetric workers.
The [case test](../../internal/ssac/testdata/helperflow/program_test.go)
sets the number of choices inside a helper based on the input. The
compiler still needs to know how many times a registration loop runs.

Each call gets its own parameter bindings. In the
[case test](../../internal/ssac/testdata/boundary/setuphelper_test.go),
the helper receives both a pointer and a copy of the input width.
The actor sees the later setup write through its pointer and the
original width through its scalar capture. A pointer must refer to
known storage. A captured pointer variable must keep its initial
binding, though the actor can still change its target.

The first [agreement tests](../../compiled_setup_helper_test.go) cover 314
exhaustive schedules. Calls in a loop that capture different cells
and repeated calls with aliases each account for six schedules.
One takes a constant branch. The other 301 exercise the first two
cases of TestWriterMutexWindows, where a helper registers the actor
observing a writer. The third
case uses a [lock acquired in setup](mutexes.md#locks-acquired-in-setup).

A helper can also receive a bound Mutex.TryLock, RWMutex.TryLock
or RWMutex.TryRLock method. The compiler checks the method wrapper
and its receiver before expanding the actor's call.
The [additional comparisons](../../internal/ssac/testdata/setuphelper/program.go)
exercise 51 schedules with different receivers and different methods
of one receiver. Four more setups in internal/modeltest cover 100
schedules where an actor probes a lock between a store and a direct
or deferred unlock.

Other callback arguments can be a local function, a generic instance or
a function literal. A local closure can capture a scalar, a scalar
atomic or a channel with a fixed setup binding. The actor reads those
cells when the callback runs, so it sees writes after registration.
It can call the function through an immutable alias. The compiler
expands the call before assigning program counters, so a callback
can pause and return a value after resuming. Mutable callback
bindings, unknown targets and captures outside these layouts still
produce a source diagnostic.

The [callback comparisons](../../compiled_setup_callback_test.go)
cover the original 128 schedules plus 44 with captured cells.
In Distinct, the same registration site offers four choices for the
first actor and three for the second.
Loop passes a generic function through another helper. Pause keeps
the argument live across a step. Callbacks that receive a worker
index and private storage need a [separate proof](lanes.md#callbacks-in-workers).

PollTwice runs two nonblocking selects in helper calls. Each call
retains its own channel binding. The load and failed compare-and-swap
variants in TestLitmus reproduce the same failures as both model modes.
The plain read variant needs a different scheduling gap before close.

## Using case inputs

The [machine constructor](../../internal/ssac/initialize.go) evaluates
scalar expressions once per [case](boundary.md#passing-case-inputs).
Typed Go locals preserve narrowing conversions and overflow. Direct
one-block arithmetic helpers can use the same local functions as
actors. Division and remainder in setup need a nonzero constant
divisor.

For a [branch](../../internal/ssac/branch.go) controlled by the input,
the compiler visits blocks after all their incoming edges and emits
assignments for each edge's phi operands. A scalar slot written on
either arm gets one local initialized before the branch. A load saves
its value so a later store through an alias cannot change it. When
all paths rejoin, specialization continues with those locals. A loop
with a known trip count can include such a branch on each iteration.
The compiler rejects cycles inside a branch and paths that would
change the allocation or actor layout.

The last Group can use a computed size. The compiler reserves enough
frames for 64 total actors, the width of the reduction masks. The
constructor checks the count before adding the earlier actors, marks
unused frames finished for deadlock checks and binds only active
frames to the compact journal. Copies of the world still include the
unused capacity. Fixed groups retain their original sizes.

## Validation

The [graph tests](../../compiled_setup_test.go) build the overlay
with the prior runners guarded, then compare every schedule prefix
with the default model and Interpret separately. The walk checks entry
labels, actor IDs, choices, state merges, invariants and termination.
Tests also emit twice from the same SSA to detect changes to the
source program. [SharedMemory tests](../../internal/ssac/testdata/setupcase/program_test.go)
exercise the model's additional memory steps under all four reductions
with Verify. The compiled overlay uses ordinary scheduling.

| Scenario | States | Steps | Paths | Exhaustive schedules |
| --- | ---: | ---: | ---: | ---: |
| Shared and per-iteration loop variables | 15 | 32 | 18 | 24 |
| Conditional groups with captured structs | 35 | 66 | 33 | 90 |
| Overlapping slices, distinct views and distinct records, each | 3 | 4 | 2 | 2 |
| Per-iteration channels | 24 | 40 | 17 | 70 |
| Register swap, integer widths and nested loops, each | 1 | 1 | 1 | 1 |
| LoopCounter | 53 | 99 | 47 | 168 |
| TestConcurrentExplore | 255 | 486 | 237 | 34,650 |

In [TestLoopFieldChanges](../../internal/modeltest/diagnose_fields_test.go),
both closures have the same entry label. They flip distinct captured
variables and increment a shared clock. A shared capture bug would
still fail when the clock reached two. The [replay check](../../internal/ssac/testdata/fixed/setupreplay.txt)
therefore checks the two cells after each step, then compares both
orders and the violation with the default model, Interpret and ModelCompare.

## Cost of registering the same actor three times

[LoopCounter](../../internal/ssac/testdata/mutex/method.go) registers
three actors with Go in a loop. The [plan comparison](../../internal/ssac/testdata/fixed/mutexplan.txt)
matches every transition against CountPlan, including lock and counter
values. All three builds visit 53 states in 99 steps and 47 paths.
Emitting separate bodies required an actor switch on each step. Sharing
the body reduced generated source from 5,867 to 2,942 bytes.

| Storage | Plan µs | Separate bodies µs | Shared body µs | Shared / plan | Upper 95% |
| --- | ---: | ---: | ---: | ---: | ---: |
| Copy | 8.996 | 9.770 | 8.894 | 0.9853 | 0.9906 |
| Compact | 11.320 | 10.770 | 10.603 | 0.9347 | 0.9420 |

Benchstat measured 8.97% less time for copy and 1.55% less for compact
when sharing the body. The separate version missed the 1.05 threshold
for copied searches with an upper bound of 1.0883. Both shared-body
bounds meet the [timing criterion](../compiled-overlay.md#5-retire-both-backends)
on this workload. All copies used 13,452 bytes and 26 allocations.
Compact searches used 15,688 bytes and 78 allocations for the plan,
15,664 bytes and 77 allocations for either fixed build.

One cold test build per binary took 7.85 s for the plan and 7.72 s for
the shared body. The first process including an audited compact search
took 1.80 ms and 1.89 ms respectively. These observations exclude
driver setup and source generation. Fixed emission took 0.50 ms.

## Lane declarations

Of the 120 analyzed setups with multiple blocks, 101 directly call
Lanes or InferLanes. At this stage the compiler could unroll the
registrations but could not represent a symmetry declaration. The
[lane study](lanes.md) follows the captured index into each worker
and compares the resulting state classes with the model.

## Reproduction

```sh
tests='^TestFixed(Setup(Replay|Global)?|Mutex(Plan)?)$'
go test -count=1 -run "$tests" .
GOFLAGS=-race go test -count=1 -run "$tests" .
CGO_ENABLED=0 GOARCH=386 go test -count=1 -run "$tests" .
SCHEDTEST_STUDY_COVERAGE=1 go test -count=1 -timeout 15m -v \
  -run '^TestCompiledFixedCoverage$' .

out=$(mktemp -d)
SCHEDTEST_STUDY_SETUP=1 SCHEDTEST_STUDY_FIXED=1 \
  SCHEDTEST_STUDY_BENCH="$out" SCHEDTEST_STUDY_BUILD=1 \
  go test -count=1 -v -run '^TestCompiledBenchmarks$' .
```

The [120 samples](setup-samples.csv) come from linux/amd64, Go 1.27.5,
AMD Ryzen 9 9950X3D2. Build the separate binary at 4df96432 and the
plan and shared binary at 7c02d191. Run from the mutex fixture
directory with GOMAXPROCS=1 and CPU affinity 12. Each of 20 rounds
runs plan, separate and shared in fresh processes, reversing order
on alternate rounds. Use the following flags on each executable.

```sh
-test.run='^$' -test.bench='^BenchmarkStudyLoopCounter$' -test.benchmem -test.benchtime=200ms
```

Use benchstat for the medians and the [mutex bootstrap](mutexes.md#reproduction)
for paired median ratios and upper bounds. The build-only measurement
used eight logical CPUs and an empty Go cache for each child test build.

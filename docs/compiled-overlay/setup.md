# Bounded setup branches and loops

The fixed emitter now follows setup branches and loops when all their
inputs are known at compile time. The [coverage survey](results.md#how-many-setups-can-use-typed-snapshots)
builds **67 of 997** analyzed setups. The two additions are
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
captured slots, records and view cells all agree. Each actor keeps
its own frame and global index. No setup loop runs during search.

The experiment charges visited instructions and copied record fields
against a budget of 65,536. It caps the setup layout at 1,024 fields,
1,024 actors, 1,024 checks and 262,144 storage units. An array or
channel can contribute up to 65,536 elements each. These conservative
limits can reject otherwise valid programs. Configurable model budgets,
general setup calls and runtime inputs remain open.

## Validation

The [graph tests](../../research_setup_test.go) build the overlay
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

## What still blocks coverage

Of the 120 analyzed setups with multiple blocks, 101 directly call
Lanes or InferLanes. The survey identifies the declarations by Go
object identity independently of the first rejection. Fifty setups
first stop at a scalar operand the compiler cannot fold, including
named loop indices. Another 41 first encounter an unsupported shared
type. Accepting an index alone would leave the symmetry declaration
unhandled.

A useful next experiment is to preserve lane declarations for actors
that index a single slice. Compare unreduced graphs first, then compare
canonical state keys and reduced searches under Verify. Include cases
where another actor reads a lane, where an index escapes and where the
model declines symmetry.

## Reproduction

```sh
tests='^TestFixed(Setup(Replay)?|Mutex(Plan)?)SSA$'
go test -count=1 -run "$tests" .
GOFLAGS=-race go test -count=1 -run "$tests" .
CGO_ENABLED=0 GOARCH=386 go test -count=1 -run "$tests" .
SCHEDTEST_STUDY_COVERAGE=1 go test -count=1 -timeout 15m -v \
  -run '^TestStudyFixedCoverage$' .

out=$(mktemp -d)
SCHEDTEST_STUDY_SETUP=1 SCHEDTEST_STUDY_FIXED=1 \
  SCHEDTEST_STUDY_BENCH="$out" SCHEDTEST_STUDY_BUILD=1 \
  go test -count=1 -v -run '^TestStudyBenchmarks$' .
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

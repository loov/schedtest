# Symmetry for workers with private slice elements

The [fixed emitter](../../internal/ssac/lanes.go) can compile six of the
101 multi-block setups that declare lanes in internal/modeltest. This
brings the [survey](results.md#how-many-setups-can-use-typed-snapshots)
to **73 of 997** analyzed setups. The public runner still uses the model.

## What makes a worker interchangeable

The compiler accepts one contiguous range of 2 to 64 workers with
one or more full, disjoint slices of scalar values. It resolves Lanes
and InferLanes by Go object identity. For consecutive registrations it
checks that the only varying capture is an immutable int index starting
at zero. A named int or alias can serve as the index. A group starting
at actor zero can instead use Actor.Index with explicit declarations.

Every index must go directly into an address calculation for one of
the declared slices. Each address can only load or store its scalar.
Other actors and invariants can see shared scalars, and actors can use
shared mutexes. No other actor or invariant can capture a lane view.
The compiler rejects an escaping index, a pointer saved elsewhere,
slice reassignment, a partial view or a second name for the same
backing. The [negative cases](../../internal/ssac/testdata/lanes/program.go)
also exercise helpers, generic calls and nested closures.

A worker row holds the continuation and the current value of each
private slot. A pause replaces the continuation. Returning clears the
saved registers but preserves the slots. The visited key sorts a copy
of these rows, leaving replay order intact. A choice is redundant only
when an earlier worker has an identical row. Workers with different
initial slot values can become interchangeable after overwriting them.
Keeping the original values in the key would miss four merges in Shapes.

## Checks against the model and schedgen

The [tests](../../research_lane_test.go) first run the compiled search
with the old runners guarded. A second build walks the full graph with
the optimized and interpreted models in turn. It compares all offers,
successors, representative actors and the partitions of both the full
and canonical state keys in both directions. Counts below follow Stats
and exclude the initial state.

| Scenario | Full states | Full steps | Symmetric states | Symmetric steps |
| --- | ---: | ---: | ---: | ---: |
| Pairs, two columns and a saved local | 143 | 264 | 77 | 132 |
| Shapes, unequal initial slots | 63 | 144 | 35 | 75 |
| Offset, another actor before the workers | 37 | 53 | 22 | 28 |
| Group, explicit Actor.Index | 26 | 54 | 9 | 12 |
| TestInferLanes, first setup | 8 | 12 | 5 | 6 |
| TestLaneWalkMatchesPersistentStates | 211 | 350 | 112 | 175 |
| TestIndependentEntry | 26 | 54 | 9 | 12 |
| TestCachedWalk | 624 | 2,000 | 69 | 140 |
| Collect | 1,124 | 4,000 | 125 | 280 |

TestEntryDependency and TestLaneReadConflict reproduce the same
panics and choice sequences on replay in both directions, including
the model's comparison mode. The latter registers a writer after
declaring the readers' slots. A separate two-worker fixture checks
SharedMemory with each reduction under Verify. A larger run timed out
on Offset after three minutes across the fixtures. The overlay still
uses ordinary scheduling.

Of the remaining 95 setups with direct declarations, 39 first stop
on an unsupported shared type and seven on an index other than a
direct access to the worker's own element. Some intentionally misuse
lanes. A useful next test is a slice of records with scalar fields.
It needs a check that a field address cannot escape to another actor.

## Matching the generated plan

In Collect, four workers each choose zero or one, pause, then add
their contribution to a shared sum. The [schedgen source](../../internal/ssac/testdata/lanes/plans.go)
uses a local for the contribution and an initial step for registration.
The overlay compiles an indexed slice whose slot the worker clears
after adding it. The [comparison](../../internal/ssac/testdata/fixed/laneplan.txt)
checks every slot against the corresponding local, the sum, all 4,000
transitions, the state classes and representative actors. Both searches
check compact rollback under Audit.

A separate array initially cost 33% more than the plan in full compact
search. CPU profiles attributed 24% of that search to array refresh.
Saving each slot with its worker removed the array journal and cut the
median from 367.3 to 274.0 microseconds, a 25.4% reduction. Allocations
fell from 101 to 92. The table gives benchstat medians in microseconds,
paired worker-row to plan ratios and one-sided upper 95% bounds. The
last column gives bytes and allocations per search for both the plan
and the worker rows.

| Search | Plan | Array | Worker rows | Ratio | Upper | B / allocs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Full copy | 288.6 | 301.3 | 297.8 | 1.030 | 1.038 | 366,492 / 39 |
| Full compact | 275.5 | 367.3 | 274.0 | 0.993 | 1.001 | 135,976 / 92 |
| Symmetric copy | 366.8 | 382.9 | 368.7 | 1.008 | 1.010 | 215,804 / 82 |
| Symmetric compact | 387.9 | 420.5 | 389.0 | 1.000 | 1.011 | 193,048 / 138 |

All four upper bounds fit the [study tolerance](../compiled-overlay.md#5-retire-both-backends).
Full copy was still 3.2% slower than the plan by benchstat. Both
backends ran fastest with full compact search. Although symmetry cut
reported steps from 4,000 to 280, the post-search symmetry check took
about 89% of sampled CPU time in both symmetric copy profiles. This
small graph gives no timing guarantee for larger worker pools.

One cold child build per variant took 7.61 s for the plan and 7.41 s
for the overlay with empty Go caches and eight logical CPUs. These
exclude source generation. The first process including an audited
symmetric compact search took 2.15 ms and 2.36 ms respectively.

## Reproduction

```sh
go test -count=1 -run '^TestFixedLane.*SSA$' .
out=$(mktemp -d)
SCHEDTEST_STUDY_LANES=1 SCHEDTEST_STUDY_FIXED=1 SCHEDTEST_STUDY_BUILD=1 \
  SCHEDTEST_STUDY_BENCH="$out" go test -count=1 -v -run '^TestStudyBenchmarks$' .
```

The [240 samples](lane-samples.csv) use Go 1.27.5 on linux/amd64,
AMD Ryzen 9 9950X3D2. Build the array binary at 38fec628 and the plan
and worker rows at 06404cc0. From internal/ssac/testdata/lanes, run
each binary with GOMAXPROCS=1 pinned to CPU 12. Alternate plan, array,
packed and the reverse order for 20 rounds in fresh processes.

```sh
-test.run='^$' -test.bench='^BenchmarkStudyCollect$' -test.benchmem -test.benchtime=200ms
```

Use benchstat and the [paired bootstrap](mutexes.md#reproduction).
Profile full/compact and symmetric/copy separately with a three-second
benchmark interval and the Go test CPU and memory profile flags.

# Reproduce a failure

The [counter test](../README.md#find-a-lost-update) fails when both
actors read the count before either writes it. The test log includes
the steps and a replay flag.

```text
--- FAIL: TestCounter (0.00s)
    counter_test.go:27: schedtest: compiled SSA runner
    counter_test.go:27: schedtest: path 3: invariant failed at counter_test.go:34
        steps: 0:add[0]/0, 0:lock/0, 1:add[1]/0, 1:lock/0, 1:lock/0, 0:lock/0
        reduced from 3 to 2 actor switches
          1. 0:add[0]/0 add[0] ./counter_test.go:30  s.Group("add", 2, func(*schedtest.Actor) {
          2. 0:lock/0 add[0] ./counter_test.go:16  c.mu.Lock() [lock c.mu@3] [unlock c.mu@3]
          3. 1:add[1]/0 add[1] ./counter_test.go:30  s.Group("add", 2, func(*schedtest.Actor) {
          4. 1:lock/0 add[1] ./counter_test.go:16  c.mu.Lock() [lock c.mu@3] [unlock c.mu@3]
          5. 1:lock/0 add[1] ./counter_test.go:20  c.mu.Lock() [lock c.mu@3] [unlock c.mu@3] c.n=0→1 done=0→1
          6. 0:lock/0 add[0] ./counter_test.go:20  c.mu.Lock() [lock c.mu@3] [unlock c.mu@3] done=1→2
        replay: -schedtest.replay=0,0,1,1,1,0
```

After finding a failure, the search looks for a shorter schedule or
one with fewer actor switches. Here it reduced the number of switches
from three to two. The `steps` line, numbered list and `replay` flag
all show the reduced schedule.

Read `1:lock/0` as actor 1 taking the lock step with choice 0. Both
actors read zero before either wrote a new value. Step 5 changes `c.n` from 0 to 1. Step 6 writes 1 again,
so only `done` changes. That leaves two completed calls and one increment.

Run one scenario in one test. Each number is the actor's zero-based
scheduler slot. In an interpreted scenario, goroutines started during
setup also take slots. Use `m.ActorID(name)` to look up a named actor.
`a.Index()` counts only registered actors. Use `2.1` for actor 2, variant 1, and `@10ms` to
advance the clock by 10 ms.

```sh
go test -run '^TestCounter$' -count=1 -args -schedtest.replay=0,0,1,1,1,0
```

Use `-schedtest.replay='[]'` to replay the initial state alone. An empty
schedule string requests a fresh search.

### Saved schedule compatibility

Use `-schedtest.replay-file=path/to/failure.json` with the same test
filter to replay a saved failure. The flag checks the scheduling rules
and supplies the steps. The `schedtest replay` and `schedtest minimize`
commands also select the recorded test and check the failure. Both
pass the complete record through a temporary file, including for
short schedules and tests using `RunTest`.

Version 2 files identify the scheduling rules in `Scheduling`.

| Scheduling | Where the choices apply |
| --- | --- |
| `model` | Ordinary interpreted and compiled SSA scenarios |
| `shared-memory` | Scenarios compiled with `SharedMemory` enabled |
| `machine` | Handwritten value machines and generated plan searches |
| `native` | Native goroutine searches and native plan replay |

When migrating from schedgen, run `schedtest explore` again to record
a model failure. A saved plan can finish early or take a different
branch under model scheduling. Versions 0 and 1 lack this information,
so model searches reject them. Handwritten machines and native searches
still accept old files. The scheduling tag does not identify a source
revision. Changing the scenario itself can still change its choices.

Explicit numeric schedules in `Options.Schedule` and
`-schedtest.replay` use the current runner's numbering and can stop
at a prefix. They carry no provenance.

A replay stops at the end of the supplied path, even if more steps are
possible. A path that uses up `MaxSteps` with another step possible
fails, as it does in a search. A longer path stops at `MaxSteps` and
fails the same way, except that a progress witness replays in full and
fails with its progress failure if it shows one. A replay does not call
`Access`, `Canonical` or the other callbacks of a reduction, so it
cannot repeat a panic in one of them. An unavailable choice fails the
test, and so does a step after the point where every actor has returned
or blocked. A replay that passes returns `Stats.Complete == false`, because it
tried one path rather than the whole search. Use `Options.Schedule` to
select the same path [from Go](../examples/race/doc_test.go).

The other search options can stay as they are. A value machine ignores
reductions, verification, workers, budgets and ordering policies during
a replay and still applies `MaxSteps` and the progress options. Only a
checkpoint has to go. A replay with one fails.

## Write a regression by name

Register read-only predicates in a compiled scenario to check what a
schedule reaches. Ordinary searches ignore these predicates.

```go
s.Predicate("reader holds slot", func() bool { return held })
s.Predicate("reader dropped", func() bool { return dropped })
```

If the owner calls `a.ChooseNamed("action", []string{"stop", "drop"})`,
the script can select "drop" even after the choices change order.

```go
var script schedtest.Script
script.Until("reader[0]", "reader holds slot")
script.Choose("owner", "action", "drop")
script.Expect("reader dropped")
script.Run("reader[0]")
script.Check(t, m)
```

`Until` requires the condition to change from false to true. `Expect`
checks the current state without taking a step. `Through` includes the
named step and skips the initial actor entry. `Run` stops when the actor
blocks or returns. An unexpected choice fails the script.
`Advance(time.Second)` requires a one-second jump
to the next deadline. The names `"timer"` and `"go"` select a runnable
callback or child when there is exactly one. Use `"timer:expire"` or
`"go:read"` to select by function or method name, including goroutines
started during setup. Omit type arguments for generic functions.
If several instances are live, `"go:read[1]"` selects the second by
actor slot, counting blocked instances. Slots can be reused after an
actor returns. An ambiguous name fails the script.

A timer selector also matches a callback due immediately that has yet
to start. If `Stop` or `Reset` can still prevent that callback, the
script takes a `timer dispatch` step before running it. That step counts
towards `MaxSteps` and appears in replay.

Use `m.ActorID("owner")` to look up a registered actor for a fairness rule.

Set `script.MaxSteps` to change the default limit of 1000 steps.
`script.WeakFair` and `script.FairActions` apply the same progress
rules as the corresponding search options.

`Check` checks transitions, termination and progress in one pass. It
returns the steps for `schedtest.Schedule`. With `-schedtest.replay`,
`Check` reruns the script and checks each actor, variant, clock advance
and the path length against the recording. Calling `m.Search` with
the same steps checks only the machine's assertions.

## Three kinds of replay

| What you use | What it does |
| --- | --- |
| `-schedtest.replay` or `Options.Schedule` | Follows one recorded schedule on the same runner |
| `plan.Replay(t, opts)` | Runs a generated plan on the native runner, replaying earlier steps to reach each branch |
| `m.ReplayNative(t, failure)` | Reruns a failure from the interpreted runner as real Go to see whether it reproduces |

For a named scenario with a registered plan, use
`schedtest.Replay(t, setup, opts)` to run the generated actors.
Use `schedtest.Test(t, setup, opts)` to run the original actors.

The rest of this page uses "replay" for the first kind unless it names
one of the others. See [native comparison](#native-comparison) for the
third.

## Save a failing run

Install the runner from a module that depends on schedtest.

```sh
go install github.com/loov/schedtest/cmd/schedtest
schedtest explore -run '^TestCounter$' -out counter.json .
schedtest replay counter.json
schedtest minimize -out shorter.json counter.json
```

`explore` runs `go test -count=1 -v` and accepts a package pattern such
as `./...`. A failing test with a recorded schedule produces a JSON
report with the package, test name, schedule and cause. The default name
is `failure.json`. The runner refuses to start when the `-out` or `-cpu`
file already exists. Give explicit Go outputs such as `-coverprofile`
a path distinct from the input report, `-out` and `-cpu`. The runner
checks for collisions before launching the tests.
If several tests fail, it saves the first by
package, test name and cause, and prints the others with their replay
flags. Only replay trusted reports from the same checkout. A report
selects which test to run and can contain private values.

Each command accepts only its own flags. Run `schedtest explore -h` to
list them. Arguments after `--` go to `go test`, for example
`schedtest explore ./... -- -timeout=1h`. Build flags there, such as
`-tags`, `-race` and `-modfile`, also select the files that the compiled
child and the [interpreted runner](model.md) read. Pass a Go source overlay
after `--` or in `GOFLAGS`. The overlay file may have a relative name.
Use absolute paths inside it. The CLI inserts native gates into the
selected sources and keeps other replacements and deletions.
Set the test pattern with `-run` before the `--`, where `replay` and
`minimize` take it from the failure file, and the profile with `-cpu`. The
runner refuses `-run` and `-cpuprofile` after the `--` when they would
replace its own. It also refuses `-c`, `-n`, `-list`, `-count=0` and
`-test.fuzzworker`, which run no tests. It rejects `-C` in all modes,
`-skip` and the schedule flags in `replay` and
`minimize`, and `-o` in `profile`. The same applies to a flag in
`GOFLAGS` that would take effect. Without a `-run` of their own,
`explore` and `profile` follow the one in `GOFLAGS`. The runner's
`-count=1` and `-v` override `GOFLAGS`, so change those after the `--`.

A flag that `go test` does not know goes to the test binary, as in
`schedtest explore ./queue -- -queue.size=4`. Put other arguments for the
tests after `-args`. The package belongs before the `--`, since the
command selects packages from that argument.

For a compiled-only run, use the same build tag as `go test`. The
command leaves compilation to `RunTest` and `RunBenchmark` in every
build. The tag disables the interpreter in the host too. Pass it
again for replay and minimization.

```sh
schedtest explore ./queue -- -tags=schedtest_compiledonly
schedtest replay failure.json -- -tags=schedtest_compiledonly
schedtest minimize failure.json -- -tags=schedtest_compiledonly
```

The CLI and plain `go test` both require test sources that build
without generated constructors supplied by the command. Move checks
inside [RunTest](compiled-overlay/boundary.md#moving-tests-to-runtest)
and remove old generated plans. For legacy tests, [check the saved
plan](schedgen.md#test-existing-methods) before using `-overlay=false`.

The CLI still inserts [native gates](goroutines.md#schedule-native-calls-with-an-overlay)
for files marked `//schedtest:native`, even with the compiled-only tag.
Use `-overlay=false` to run the files as written. This skips those
gates and the check for saved plans.

The exit status is 0 when the tests pass and 1 when they fail or the
runner cannot start them. `replay` and `minimize` exit with 1 when the
recorded failure reproduces or go test fails before recording any
failure, as when the package does not build, and with 3 when the test
ran without the recorded failure. For panics the runner checks the
recorded payload type as well as the cause text. Older reports without
a type still match by text alone.

Two functions can each declare a type with the same name. The
interpreter includes the declaration number in the type it records.
For a native panic, reflection hides that number. If a local type is
possible or its source is unavailable, the report also identifies the
type inside the exact test executable. Rebuilding a different executable
can require a new report for such a panic.

An interrupt, SIGTERM or a closed terminal stops the tests. The runner
then saves the failures recorded so far and exits with 1. On Unix it
first gives the processes of the tests up to 10 seconds to clean up. A
second interrupt or SIGTERM kills them at once, and the runner still
saves the failures. It takes a signal within 250ms of the first for a
repeat of that one. On Windows the first signal already kills them.
Under `nohup` the tests keep running when the terminal closes. The tests run in the
background of the terminal, so one that opens `/dev/tty` hangs when it
reads, and with `stty tostop` when it writes. Their standard output and
error reach the terminal through the runner. A process that the tests
leave behind keeps that pipe open. The runner then waits 10 seconds after
`go test` ends and drops later output.
Usage errors exit with 2. For scripts, `minimize`
replays and saves the original path. Removing steps could bypass
the commands and predicates that define the regression.

For ordinary searches, minimization tries deleting
steps and grouping consecutive runs of the same actor. It replays each
candidate and checks the failure signature. The search stops after
at most 256 attempts, so the result may still contain unnecessary steps.
A shorter prefix can strand a native waiter. In that case, provide a
[Stop callback](goroutines.md#blocking-calls) so the search can try it.

## Inspect the state

A [generated plan](schedgen.md) can show the source line, local variables
and changed fields for each step. Call `plan.Explore(opts)` to inspect a
failure without failing the test immediately.

```go
_, err := plan.Explore(schedtest.Options{})
var failure *schedtest.Failure
if errors.As(err, &failure) {
	t.Log(failure.Timeline())
}
```

`Path` holds the original schedule. If the search found a shorter one
or a schedule of the same length with fewer actor switches,
`Shorter` holds it. Use `schedtest.Schedule(failure.Reproducer())` to
get the schedule printed with the failure. It prefers the reduced path,
then the requested replay schedule, then the original path.
Use `Cause` to inspect the original error. The report shows the error
from the reduced schedule when available, so details such as the order
of calls can differ. See
[TestLostHit](../examples/race/race_test.go) for a replay of the result.

- `failure.WriteHTML(w)` writes a standalone report. It links fields to
  their last observed changes and can include private test data.
  Select a step to follow earlier steps of that actor, shared writes
  it observed and notifications that woke it. The checkbox hides
  unrelated steps. The interpreted runner shows source lines and live scalar
  values. The reports also record synchronization events and draw blocked
  actors and resources using [layout](https://github.com/loov/layout).
- `failure.WriteWaitGraph(w)` writes just the SVG. A mutex points to its
  last observed acquirer. Go permits a different goroutine to unlock
  it. A condition has no owner. Inspect `failure.WaitFor` for the step
  where the actor waited and the last signal or broadcast.
- `failure.WriteRegression(w, "race", "TestRestoreSavedPlan", "newRestore")`
  writes a test for a new `_test.go` file. This example uses the
  [historical race plan](../internal/ssac/testdata/baseline/race_plan.txt)
  and a failure from `newRestore().Explore(schedtest.Options{})`. For a native failure the test
  calls `Plan.Replay`, so supply a plan with the same goroutine setup.
  The zero-argument constructor must recreate the inputs and checks. In particular,
  `newPageHits` alone would omit the extra check in `TestLostHit`.
  The test repeats `Stutter` and
  `WeakFair`. A progress failure found with `FairActions` returns an
  error, because the callbacks cannot be written out. To generate a test
  of another shape, start from `failure.ReplayOptions()`, which returns the
  same options as Go source.
- `failure.WriteScenario(w, "race", "TestRestoreSavedScenario", "Restore", cfg)`
  writes a test for a package-level scenario such as
  [Restore](../examples/race/race_sched_test.go). It embeds the reduced schedule.
  For a native failure it calls `schedtest.Test` and ignores `cfg`.
  Otherwise it declares the model settings with `RunTestWithVariants`
  unless the config explicitly requests the interpreter. For a script
  failure it writes the
  named commands, including `Expect` and `Until`. Use this method for
  scripts since a plan alone cannot replay their predicates. A progress
  failure found with `FairActions` returns an error here too. Keep the
  setup and any replacement functions in the test package.
- `schedtest.MinimizeInputs(input, smaller, run)` tries up to 256 smaller
  inputs, such as fewer readers. Return candidates in preference order
  from `smaller`. Rebuild the plan in `run` and return its exploration error.
  Searches called synchronously by `run` ignore `-schedtest.replay`, which holds a schedule
  for a single input. A candidate is kept when `failure.Matches(err)`.
  That accepts the same violation or fault, a panic whose value has the
  same type and text, or any deadlock. It ignores detail such as a
  linearizability history. Option errors and exceeded step limits never
  match. Schedule minimization and [`linear.Spec.Minimize`](linear.md#reducing-a-failure)
  use the same test.

## Inspect a search

Select a step on the HTML timeline to highlight earlier unlocks, waits
and notifications involved in that step. Choose two step numbers to
compare recorded fields, including changes that span several steps.
Source links are relative to the report. Save it beside the test files
or serve it with a source viewer that understands `#L42` fragments.

To record a graph, pass a fresh `StateGraph` to a serial value search.

```go
var graph schedtest.StateGraph
stats, err := plan.Explore(schedtest.Options{Graph: &graph})
```

Use `graph.WriteSVG(w)` on success or failure. A failure's HTML report
includes the graph. Equal snapshots share a node. Red edges mark the
original failing path, which can differ from the minimized timeline.
The default limit is 128 distinct transitions. Increase `graph.Limit`
before the search for more detail. `graph.Truncated` only describes
the drawing. Check `stats.Complete` for search coverage.

Choose an outgoing edge under the graph to build a replay path. Back
undoes one choice. The slider and arrow keys move through the minimized
timeline. Use `failure.CausalChain(step)` for the selected event and its
recorded dependencies in schedule order. With `SharedMemory` a write
also identifies the earlier read and any intervening overwrite.

Graph recording supports a single traversal. Omit checkpoints, parallel
workers, verification, compact mode and speculative order reductions.

## Profile a search

```sh
schedtest profile -cpu rowbuffer.cpu -run '^TestInterruptible$' ./examples/rowbuffer
go tool pprof rowbuffer.cpu
```

The CLI combines CPU samples from the host and the children started
by `RunTest` and `RunBenchmark`. For a benchmark use
`schedtest profile -cpu bench.cpu -run '^$' ./examples/rowbuffer -- -bench '^BenchmarkInterruptible$'`.
The combined profile includes setup and the work of the host.
Time spent waiting for a build has little CPU cost in the test
processes. Measure build latency separately.

An abrupt exit can leave a profile incomplete. In that case the
command reports an error and leaves the destination free. A short
run can produce a valid profile with no samples. Plain
`go test -cpuprofile` only profiles the host.

Profile one package at a time. The runner prints search counts and a CPU
summary. For a native test, pass `Options{Profile: &profile}` with a
fresh `schedtest.Profile` to count setups, replayed steps, checks,
snapshots and bytes in the outer snapshot.

## Native comparison

For a failure from the interpreted runner, call
`result, err := m.ReplayNative(t, failure)`. This reruns the path with
full state copies, then runs the real Go scenario with actor entry,
Step and Choose in the recorded order. For a linearizability test it
also checks the native history against the same sequential step.

An error means the comparison could not finish. Inspect
`result.Reference` for the full-copy outcome. On success,
`result.Reproduced` reports whether Go reached the same failure.
`result.Native` holds the native error, if any.

Native replay bypasses the functions listed in `result.Replacements`
and runs their original implementations. Use it only when those calls
are safe in a test and actors can stop at explicit steps. Go controls
locks, atomics and channels between steps. A different outcome can
come from scheduling or a replacement. Replay rejects clock-driven
scenarios, dynamic goroutines, automatic memory steps, deadlocks,
failures from `Stutter` and paths with no visible native step.
Replay only skips an implicit step when it has a single choice and
continues the current actor. If the model switches actors or stops at
an implicit step, Go could run past that point before the scheduler
could stop the actor. Put an explicit Step there to control the order.
It rejects mutable modeled globals, including maps and channels the
scenario could change, because native runs share those with the test.
Replay also checks pending defers on a copy of the last state before
running Go. The failing actor unwinds first. Replay cancels parked
actors one at a time in registration order. It stops if the full-copy run or cleanup encounters an
invalid mutex unlock, which would terminate the test process. Cleanup
must finish without blocking or requiring another explicit step.

A contract, rejected call or instruction limit can end an actor inside
a step. Replay refuses to run past such a stop. When comparing a
recovered type assertion or map-key panic, replay also refuses a type
whose Go identity it cannot establish, such as a local named type.

A panic in a sequential specification is compared by value, as for
a compact plan. Two separately allocated error pointers can have
the same contents even when one is a private package sentinel.
This includes custom errors, `errors.New`, `fmt.Errorf` with `%w`
and `errors.Join`.
The same applies to two channels with the same type, length and
capacity, and to two values of type `unsafe.Pointer`.
Unless another difference settles the comparison, replay reports
that it cannot compare the values. Reusing the same sentinel or
channel in both runs preserves its identity.

`Verify` uses the same comparison for errors returned by checks.
If it cannot compare two failure causes, it reports an inconclusive
comparison and wraps the original failure. Use a shared sentinel or a
value such as `schedtest.Violation` for repeatable comparisons.

Use `Actor.Fatal` or `Actor.Fatalf` for assertions in scenarios you
plan to replay. Replay rejects a closure that captures a `*testing.T`
because Go would report assertions directly to that test.

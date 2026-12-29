# Troubleshooting

Run just the test you are working on with `go test -v -count=1 -run '^TestCounter$'`.
Replace `TestCounter` with your test name. After a successful compile,
`Check` logs `schedtest: compiled scenarios`.

## The test needs a compiled scenario

Call [Run](compiled-overlay/boundary.md) once in a top-level test and
move the model call, subtests and cleanup into its callback. For a
benchmark use [RunBenchmark](compiled-overlay/boundary.md#running-benchmarks).
Adding the private `schedtest_ssa` build tag yourself skips the build
that supplies the scenarios.

For an undeclared source variant, pass the config to
[RunWithVariants](compiled-overlay/boundary.md#declaring-source-variants)
and select it inside the callback. Keep the config deterministic across
processes. In a package using [CompiledTestMain](schedgen.md#compile-a-test-package),
declare the variant and its owner in `TestMain`. For old generated
constructors, [migrate the caller](schedgen.md) and remove the saved files.

## The test passes but I know there is a bug

Write down the shortest sequence that would expose it. For the
[counter](../README.md#find-a-lost-update), both callers must read zero
before either writes. Check three things.

1. **Can the actors share the same data?** Create one counter in setup.
   A counter inside each actor gives the test two unrelated counters.
2. **Can the scheduler switch at the right moment?** Look for a
   [scheduling point](#the-actors-never-switch-where-i-expect) between
   the read and the write.
3. **Would the check catch it?** After an update is lost, `c.n <= done`
   still holds. In this example `c.n == done` catches the missing write.

If all three are true, check [whether the search finished](#the-search-stops-early).
A bug that needs a third caller also needs a test with three actors.

## The actors never switch where I expect

On the compiled model, a call to `c.Add()` can pause at a mutex lock
inside the method. Ordinary reads and writes between locks usually run
in one step. To explore a switch between the load and store in `n++`,
use `schedtest.ModelConfig{SharedMemory: true}.Check(t, setup, schedtest.Options{})`.
See [what runs](model.md#what-runs) for the limits of this mode.

On the native runner, put `a.Step("book")` between checking availability
and booking the seat. The scheduler can then run a second customer in
the gap. See the [flight example](goroutines.md#mark-the-steps).

## Check reports an unsupported call

Read the file and line in the error, then follow the call path to the
unsupported operation. If a method calls `strconv.FormatInt` just to format
an ID, you can [supply a replacement](model.md#external-calls). If the
library's behavior matters to the test, use [the native runner](goroutines.md)
and mark the steps you want to explore.

## Check asks me to move a captured variable

An actor can capture a counter created in setup. The setup function
itself cannot capture a counter from the surrounding test. Move
`var c Counter` inside `func(s *schedtest.Scenario)`.

For an input such as a caller count from a table, pass the value to
[CheckCase](first-test.md#vary-the-input). Setup receives it as its
second argument. The model also allows a captured `*testing.T`
for [supported test methods](model.md#setup-and-inputs).

## The search stops early

A passing test means the paths it tried passed. `MaxRuns`, `TimeLimit`
and a preemption bound can leave choices unexplored. Replaying a single
schedule also sets `Complete` to false. Remove the replay flag and any
limits you set, then run the test again.

`MaxSteps` works differently. If a path needs another step after that
limit, the test fails. Check for an unintended loop before raising it.
See [search limits](search.md#limit-the-work).

## Replay diverges or a step is unavailable

Use the `replay` flag from the failure log. The numbered steps can
differ from the original path when schedtest shortens a failure.
Run the same test, input and runner that produced it.

- **Step unavailable.** The actor or variant cannot run at that point.
  Changing the code, actor registration order or input can invalidate
  an old schedule. After a fix, run a fresh search without the flag.
- **Replay diverged.** The native runner saw different choices or state
  while repeating a path. Create fresh state in setup. Keep actor order
  and labels stable. If one step wakes several goroutines, Go can run
  them in different orders. Try [controlling the wakeup](goroutines.md#choose-who-wakes-up).

## A receiver deadlocks

Look for the blocked actor at the end of the report. In the
[channel example](../examples/channel/channel_test.go), removing
`close(jobs)` leaves the consumer waiting for a second receive.
The report identifies actor 1 and points to the second receive.
Restore the close after the last send.

## The search takes too long

Start with two actors and one call each. Increase one input at a time
and compare `Stats.States` and `Stats.Steps`. A loop that increments
a retry counter can create a new state on every pass.

For a short trial, set `MaxRuns`. For a full search, try
[search options](search.md#speed-up-a-value-search) on a small case
first. For repeated searches, compile once and reuse the machine.

## When should I run the race detector?

Run `go test -race ./...` on tests that exercise the implementation
with real goroutines. The model works on copies of the program's
memory. Keep ordinary Go tests or [native scenarios](goroutines.md)
that exercise the original code.

The [lost update](../README.md#find-a-lost-update) can happen even when
every access holds a lock. The race detector checks concurrent memory
accesses. The invariant checks whether the counter kept both updates.

# Compiler fixtures

Go skips `testdata` when expanding `./...`. The [root drivers](../../../compiled_defer_test.go)
run these scenarios. To run just the framed divide case from the repository root, use

```sh
go test -count=1 -v -run '^TestCompiledDeferredDivide$/^frame$' .
```

Omit `/^frame$` to check both layouts. The driver loads the scenario once,
builds both machines and runs each selected layout in a separate process.

## Adding a case

* For public behavior, write a Go test beside the scenario and call
  `runGoTests` with its exact name from the appropriate root driver.
  The driver checks Go's run and pass events. A missing or skipped test fails.
* To compare state graphs, use `checkFixedGraph` with the expected states,
  steps, merged runs and exhaustive runs. The [shared checks](../../fixturetest)
  compare the specialized machine with an independently compiled managed
  reference. Pass only the setups the case exercises.
* For a helper that must work inline and in a frame, follow
  [DeferredDivide](structcase/defer_divide.go) and
  [its checks](structcase/defer_divide_checks_test.go). Register the setup
  and helper with `runStructCase`. The driver verifies the emitted call
  layout and requires both the compiled and comparison checks.
* If an assertion needs generated fields, put the Go file in the scenario
  package's `_checks` directory. The overlay compiles just that file with
  the generated machine. Use `checkFixedFixture` for `checkCompiled`, or
  `compareFixedFixture` to require `checkCompare` as well. Keep the
  `_checks/name.go` literal in a `compiled_*_test.go` driver. The
  [inventory test](../../../compiled_fixture_test.go) checks for missing,
  duplicate and unreferenced files.

Prefer a named setup. If the literal itself matters, use `fixtureSetup`
with its table key. An empty key requires a single setup. Inserting a
different literal must not change which scenario the test exercises.

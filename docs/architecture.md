# How the runners fit together

## Choosing an entry point

Start with `schedtest.Check(t, setup)`. It uses a generated plan when
one is registered for setup. Otherwise it compiles the source. Use
`ModelConfig.Check` to force the interpreted runner or supply replacements.
For table tests, `CheckCase` copies a value into each scenario.

Use `Compile`, `CompileCase` or `CompileLinear` when you need the machine
itself. Call its `Explore` method to inspect an error or `Search` to fail
a test. Compilation fixes the scenario, while each search chooses its
own bounds and reductions. State IDs belong to one machine.

Use `Test` for native execution with explicit scheduling points. Its
error-returning counterpart is the package function `Explore`. The
`model` package keeps the symmetry declarations, the two-runner `Both`
helper and older wrappers such as `model.Test` that call these functions.

## Execution

A scenario describes actors and checks. The native runner starts real
goroutines. The other two runners expose a `Machine` to the same search
in `machine.go`.

| Runner | Who advances an actor | How a branch is restored |
| --- | --- | --- |
| Native | Go inside a synctest bubble | Start a new bubble and replay the prefix |
| Generated | Code emitted by schedgen | Copy a Go value or undo journaled writes |
| Interpreted | The SSA interpreter in model | Select a saved state ID |

Keep choice numbering, replay, failure formatting and search options
shared. A machine supplies its own step locations and can supply field
changes for opaque snapshots. Both source tools use `internal/gosource`
for build selection and package imports. The native runner has no SSA
dependency.

## Why keep three runners?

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

Run `go test ./examples/race -run '^TestGenerated$' -v -count=3`.
These baseline medians predate the register interpreter and were
measured on an Apple M1 Pro with Go 1.27.1. The times exclude
generation and SSA loading. The first package load took 411 ms.

| Runner | States | Steps | Search |
| --- | ---: | ---: | ---: |
| Generated | 1,120 | 2,804 | 0.36 ms |
| Interpreted | 1,827 | 4,920 | 5.2 ms |
| Native replay of the generated plan | 1,120 | 14,156 | 24 ms |

The interpreter schedules entry into each actor. Replay repeats the
steps leading to each branch. The different step counts matter when
comparing search times.

Use SSA for new support for ordinary Go methods. Keep the generator for
fixed layouts. Its direct field accesses and typed copies still pay off
on this example. Before replacing its source front end, an SSA backend
would need to preserve channel and select behavior, replay numbering
and compact rollback. Compare the same schedules and final states before
comparing speed.

## Checks for changes

Use `go test . -fuzz FuzzReductions` to check value machines with changing
resource dependencies. Run `go test ./...` for the differential seeds and small exhaustive
comparisons. Use `go test ./model -fuzz FuzzCopiedProgram` to vary
generated expressions. The oracle runs the compiled Go program and
compares its observable traces with the interpreter.

`BenchmarkTransfer` measures repeated searches on a compiled machine.
`BenchmarkRetained` estimates live bytes per state after collection
for a fresh machine with a large, sparsely written slice. It includes
machine metadata. Use the same toolchain and machine for comparisons.

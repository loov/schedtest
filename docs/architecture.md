# How the runners fit together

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

Avoid adding another traversal to the interpreter. A journal of state
IDs would only save and restore one integer. Avoiding the actor copy
would require mutable stack frames and an undo record for every
register write. Measure that cost against the existing copy of the
selected actor before changing the representation.

## Checks for changes

Run `go test ./...` for the differential seeds and small exhaustive
comparisons. Use `go test ./model -fuzz FuzzCopiedProgram` to vary
generated expressions. The oracle runs the compiled Go program and
compares its observable traces with the interpreter.

`BenchmarkTransfer` measures repeated searches on a compiled machine.
`BenchmarkRetained` estimates live bytes per state after collection
for a fresh machine with a large, sparsely written slice. It includes
machine metadata. Use the same toolchain and machine for comparisons.

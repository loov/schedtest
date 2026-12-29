# Maps in typed snapshots

> [Historical compiler study](../compiled-overlay.md#research-archive).
> See [the supported Go subset](../model.md#scope) for managed map behavior.

The [map compiler](../../internal/ssac/maps.go) follows a map from
`make` through captures, assignments, type changes and arguments to
inlined helpers. Its layout depends on where the allocation runs.

* A map created in setup has one table in the world. Two variables
  initialized from that map share entries. Rebinding a captured map
  variable would change which table a later load reads and is rejected.
* A map created in an actor has a private slot in its frame. Workers
  executing the same instruction get separate maps. A suspended
  iterator keeps the table alive even if the actor has no further
  direct uses of the map.

Each table has a count and two fixed arrays for keys and values.
Insertion keeps keys sorted. Deletion shifts the remaining entries and
clears the vacated slots. This gives equal maps the same comparable
representation regardless of insertion order or earlier values.
A range saves its initial keys. On each advance it skips deleted keys
and looks up the current value, including any replacement made during
a pause. A new key outside the saved list stays out of that iteration.

## Capacity and dependencies

Each update reserves room for one new key per worker sharing the
table. A constant key needs just one slot per site per worker across
loop trips. For other keys the compiler walks the expanded blocks of
[fixed counting loops](../../internal/ssac/loops.go). It multiplies
the bounds of enclosing loops using the initial counter and the
position of the test. A final failed test needs an extra slot when
the header can also write. The proof covers updates in callees.
The compiler rejects a bound above 1,024 slots and dynamic insertions
whose bound would depend on the very table being sized.

A table is one physical journal entry. Separate dependency bits let
the scheduler distinguish writes to different constant keys when
there is space in the mask. Unknown keys, iteration, length and
clear cover the table. Rollback restores the physical entry.

With SharedMemory, loading a captured map variable introduces a
scheduling point. Two aliases can name different variables even
when they refer to the same table. Entry operations stay within
the current step. The [concurrent edit test](../../internal/ssac/testdata/maps/compiled_test.go)
checks 29 optimized runs and 90 runs in both reference and comparison
modes. The [graph tests](../../compiled_maps_test.go) compare each
prefix with the model, including deletion and reinsertion during range.

## Pointer values and limits

A setup map can also contain pointers into modeled scalar arrays.
The table stores the backing array identity and offset. A pointer
saved before deletion still refers to its element after resume.
Missing keys yield nil. The tests replay a read and a write through
nil and compare the fault value, type and path with the interpreter.

The compiler can preserve an early lookup across an expanded call
when it proves that no intervening update can affect the value.
The [combined fixture](../../internal/ssac/testdata/dynamic/compiled_test.go)
uses this for an assignment through a map entry. Pointer entries
currently need direct actor lookups and setup initialization. Their
iteration, mutation through map assignment and SharedMemory layout
remain open. Other limits include nil maps, composite keys, floating
point keys and maps that escape their allocating frame.

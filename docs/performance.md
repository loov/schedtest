# Tuning an interpreted search

Start with `schedtest.Options{}` and a small case. Record the elapsed
time, `Stats.States` and `Stats.Steps`. Change one option at a time
and check that the search still finishes.

- If many schedules lead to the same result, try [reductions](#reductions).
- If several workers each own a slot, see [indexed slices](#indexed-slices).
- If each step does a lot of computation or the search retains too
  much memory, see [speed and memory](#speed-and-memory).

For limits, checkpoints and options shared with generated plans, see
[search options](search.md).

## Reductions

For small finite examples,
`schedtest.Options{Verify: true}` compares the reached states or failure
with exhaustive execution.

- `schedtest.ReductionEntry` tries read-only actor starts in registration
  order. This helps when many actors begin by taking the same mutex.
  The acquisitions still run in every order. If a later step changes
  an input of an early start, the search restarts without the reduction.
  Use an unlimited serial safety search with the original model callbacks.
- `schedtest.ReductionDynamicOrder` compares successors in both orders. It also
  works with timers. Every clock advance clears the sleep set.
- `schedtest.ReductionPartialOrder` infers which heap words and clock reads and
  writes each step makes. Probing can cost more than it saves. With
  `Symmetry` and [indexed slices](#indexed-slices) it needs cacheable
  steps, no tracing and an unlimited path count. [How the interpreted
  runner reorders steps](architecture.md#interpreted-reductions)
  describes the details.
- `schedtest.ReductionDPOR` uses [dynamic backtracking](search.md#equivalent-actors-and-independent-steps)
  including on timed models. A clock advance wakes all sleeping choices.
  Try it when actors update disjoint slots.
  A shared lock can make most steps dependent. The model tracks buffered channels, reader locks,
  wait groups and Once. Contexts and unbuffered handoffs still
  require conservative conflict checks.
- `Symmetry: true` is available for groups whose initial registers
  and continuations match. A live actor index distinguishes members.
  For workers with private columns or reader slots, see
  [indexed workers](search.md#indexed-workers).

### Temporary buffers

Declare `schedtest.Scratch(s, buf)` in setup if the actors rebuild the
buffer before using it in each step. For example, a writer can call
`clear(buf)`, mark ready readers and test for a quorum while holding
a lock. The interpreter discards the marks at the next scheduling point.
A read before a write in the same step fails, even through an alias.

The declaration covers the current slice elements. It does not follow
a replacement backing array. Keep scratch storage separate from
`Lanes` and out of invariant checks. No search option is required.

### Indexed slices

For one producer followed by three interchangeable readers, declare
`schedtest.Lanes(s, 1, readers)` at the end of setup. Actor 1 owns
`readers[0]`. Repeat the declaration for each parallel slice.

If reader zero has a special role, declare only the interchangeable
readers with `schedtest.Lanes(s, 1, readers[1:])` when their actor
numbers start at one. A captured index of a named int type can start
at the first actor number or at zero. A loop that picks the first
eligible reader gives priority to lower indices and breaks symmetry.

If the readers run the same closure and directly index captured
slices with the same loop variable, use `schedtest.InferLanes(s, 1, 3)`
instead. It rejects computed indices and uses of the index outside
a subscript. Use `m.Explain(schedtest.Options{Symmetry: true})` to see
which captures and slices the model recognized.

Keep the index fixed. If it has a named type, reserve the type for
the actor's own ID. Other actors and checks must treat every permutation
of workers and their data identically. Symmetry is unavailable when
the worker closure, or a closure nested in it, subscripts any other
slice, array, string or map with its index or with arithmetic and
conversions of it. A named index wins over a plain int counter, but two
captures of the same kind that both count the workers are ambiguous.
Inference checks how the workers index the slices. Neither check
follows the index through calls, struct fields, interfaces, tuple
results or local variables whose address is taken, so they cannot
prove that the entire program is symmetric.

Only a worker may keep a reference to its own slot, as a pointer, a
slice or in a closure. It can hold it in its variables, in its slot or
in an object that nothing else refers to. Symmetry swaps the slots but
cannot change an address, so a reference elsewhere would make different
states look the same. The search then stops with a configuration error
that starts with `symmetry unavailable: Lanes:`. These need another form
or a search without `Symmetry`:

- A worker stores its pointer in shared memory, such as
  `owner = &slots[id]`, sends it on a channel or captures it in a timer
  callback. An object that setup created around a slot counts as well,
  and so does the worker's `*schedtest.Actor`, as in `leader = a`.
- Another actor holds a pointer to a slot, or to an object that setup
  created around one, across a scheduling point.
  Loading an atomic field of each slot in a loop does this, because each
  load is a step. Reading all slots under a mutex does not.

A worker can also have setup data that `Lanes` does not declare, such as
a counter, a struct or a channel made in the loop that starts the
workers. Symmetry leaves this data in place and swaps two workers only
if theirs changed alike, so declaring a slice instead merges more
states. If a table such as `stats[i]` tells whose struct it is, storing
one in shared memory counts as a reference to its worker. The search
does not compare the values that setup gave this data. A reader that
treats `weight[i]` and `slots[i]` as a pair needs equal weights.

Common data that leads to every slot is not a reference to one of them,
even if it also has a pointer to a leader.

Pointers that setup stores and no actor changes are allowed. In a map
this holds for each entry, so actors may edit the others. Clearing one
pointer of a table is refused, because the rest then names particular
workers. The check follows references only. A worker's index stored in
shared memory as a number, such as `owner = int(id)`, also names one
worker and is not detected.

Run `Symmetry` with `Verify` on small inputs first. Verification
replays adjacent swaps on the full graph and uses those swaps to
compare reachable states independently of the sorted key.

## Speed and memory

Try `-compiled` when actors do a lot of arithmetic or slice indexing
between scheduling points. Compare the total time for the same search
with and without the flag, including the time to build the test overlay.

```sh
go install github.com/loov/schedtest/cmd/schedtest
time schedtest explore -run '^TestCounter$' .
time schedtest explore -compiled -run '^TestCounter$' .
```

The overlay compiles loads, stores, slice indexing, integer arithmetic
and comparisons. In a function with branches it also compiles the
branches and loops between them, so a loop over a slice runs as Go code
until it reaches a call or a scheduling point. Inside a loop, reads
from the same 16-word heap page skip the snapshot memory, unless a
reduction probe, access tracking or history watches them. In one
measurement, a search whose steps read and wrote a slice in nested
loops ran 3.5 times faster than interpreted. The overlay leaves the package
files alone. Calls and scheduling still use the interpreter. Short
searches can spend more time building the overlay than they save
during the search. Check `m.CompiledBlocks` to see how many blocks and
regions a machine linked.

Use `schedtest.ModelConfig{Interpret: true}` to bypass both compiled
blocks and cached actor transitions, either to compare speed or when you
suspect either. In an indexed symmetry search, workers serialize access
to interned program data, so adding workers can slow it down. Pass a
callback in `Options.Storage` to see the bytes retained by interned
data, the visited index and cached transitions separately.

Use `m.StorageBytes()` for an estimate of the snapshot payload. In a
serial safety search, `schedtest.Options{MaxBytes: 64 << 20}` returns
`schedtest.ErrStorageLimit` and an incomplete result if the estimate
exceeds 64 MiB. The limit is checked at step boundaries. It excludes
compiler data, map overhead, spare capacity and search bookkeeping.
A process can use considerably more memory.

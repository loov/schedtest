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
of workers and their data identically. A named index wins over a plain
int counter, but two captures of the same kind that both count the
workers are ambiguous.

The model follows the captured index and `a.Index()` through conversions,
locals, fields, pointers, closures, the functions that the workers call
and their results. A worker may use its index only to select its own lane:

- `slots[id]`, `&slots[id]` or `w.slots[id]` in a slice that Lanes or
  Scratch declares
- `slots[id : id+1 : id+1]`. Without the third number the capacity, and so
  the index, would show.
- the lane of the other worker of two, as in `slots[1-id]` or
  `slots[(id+1)%2]`. With three workers `slots[(id+1)%3]` puts them in a
  ring, which not every permutation keeps.

It may also compare the index if the result is the same for every worker, as
in `if id >= len(slots)`, or to skip its own lane in a loop that starts at
the first slot and visits all of them, as in
`for i := range slots { if i != id && slots[i] > 0 {`.

Any other use makes symmetry unavailable, and the reason names the line.
This includes other comparisons, as in `if id == 0` or
`&slots[id] == &slots[0]`, a subscript of an undeclared slice, array,
string or map, other slices of the lanes such as `slots[id:]`, a change of
the index, and a conversion to an interface, as for `fmt.Println(id)`.
Storing or passing the index is fine as long as the model can follow it,
so not through a channel, a map or a function without Go code, such as
`strconv.Itoa`.

Symmetry treats two states as one if trading workers turns one into the
other. Only the slots and the workers move. If anything else refers to one
worker, that worker keeps its place until the reference is gone, and only
the others trade. This never hides a state, but the search visits more of
them. A worker keeps its place while

- shared memory, a channel, a timer callback or another actor refers to
  its slot, as in `owner = &slots[id]`, to its `*schedtest.Actor`, as in
  `leader = a`, or to setup data that belongs to it
- another actor has chosen it, for example with `Choose`, and still needs
  the index
- an entry of a table that names it, such as `stats[i]`, no longer has
  its setup value.

A worker can hold references to its own slot and data freely. Its data is
what setup made for it and `Lanes` does not declare, such as a counter, a
struct, a context or a channel made in the loop that starts the workers.
Two workers can trade places only if setup gave their data the same
values, apart from the captured index, and it changed alike since.
Workers with different weights never trade, even if each weight equals the
worker's index.

An actor that visits the workers in a fixed order over several steps tells
them apart by its position in the code. Loading an atomic field of each
slot in a loop does this, because each load is a step, and so does taking
the lock anew for each slot. An actor also tells them apart if it keeps
what it read at some position over a step, as `x := slots[0]` or
`old := slices.Clone(slots)` do, or stores it in shared memory. No states
merge in such a program, and `Explain` names the line.

Reading all slots under one lock does not count, and the result can be
kept if the loop treats them alike. The model accepts a loop over all
slots that adds up, counts, combines bits with `|` or `&`, takes the
largest or smallest value, or looks for any match. It does not accept a
loop whose result depends on the order, such as `n = 10*n + slots[i]`, or
one that starts after the first slot. Code that recovers from a panic sees
how far a loop got, so no states merge if a program with such a loop calls
`recover`. A worker is one of the lanes itself, so it cannot check a fixed
slot such as `slots[0]` either, even within a step. No states merge either if setup gave
every worker different data, such as a weight.

Symmetry is unavailable, with the reason in `Explain`, for more than 64
workers and for the uses of the index described above.

The search does not detect everything that names a worker:

- a number in shared memory that names a worker but does not come from its
  index, such as a counter that hands out slots
- a check of one position, such as `slots[0]` alone, within a step of an
  actor other than the workers or in an invariant
- a loop within a step that takes the first eligible slot
- an actor that visits the slots over several steps and finds them through
  an interface or a slice that setup did not store in a variable
- a table that pairs with the slots by position, such as `weight[i]` or
  `timers[i]`, if its entries do not lead to the slots and the workers do
  not capture them.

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

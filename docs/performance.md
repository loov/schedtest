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
`for i := range slots { if i != id && slots[i] > 0 {`. The loop counter may
then select only from slices that Lanes or Scratch declares.

A worker may name itself in the message of a failure, as in
`a.Fatalf("worker %d", id)` or `panic(fmt.Sprintf("worker %d", id))`. The
search reports one of the failures that differ in this number alone. Such a
panic makes symmetry unavailable if the program calls `recover`.

Any other use makes symmetry unavailable, and the reason names the line.
This includes other comparisons, as in `if id == 0` or
`&slots[id] == &slots[0]`, a subscript of an undeclared slice, array,
string or map, a map keyed by `&slots[id]`, an argument of `defer` in a
function that a timer or another actor runs, other slices of the lanes such
as `slots[id:]`, a change of the index, and a conversion to an interface, as
for `fmt.Println(id)`.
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
  `leader = a`, to its element of a Scratch slice, or to setup data that
  belongs to it
- another actor has chosen it, for example with `Choose`, and still needs
  the index
- a function that captured its index is in shared memory, a timer or a
  channel, as after `i := id; hook = func() bool { return slots[i] > 0 }`,
  or another actor runs that function
- an entry of a table that names it, such as `stats[i]`, no longer has
  its setup value.

A worker can hold references to its own slot and data freely. Its data is
what setup made for it and `Lanes` does not declare, such as a counter, a
struct, a context or a channel made in the loop that starts the workers.
Two workers can trade places only if setup gave their data the same
values, apart from the captured index, and it changed alike since.
Workers with different weights never trade, even if each weight equals the
worker's index. If a worker extends a slice, as in `buf[:n]`, that includes
the elements between the length and the capacity of every slice from setup.

No states merge, and `Explain` names the line, if an actor can tell the
workers apart by position. It does if it keeps what it read at some
position over a step, as `x := slots[0]` or `old := slices.Clone(slots)`
do, or stores it in shared memory. It does too if it checks one position,
such as `slots[0] > 0` or `slots[0] && slots[1]`, even within a step. This
holds for invariants as well. A number that selects a slot, such as a turn
counter in shared memory, counts as a position too. Write such a check as a
loop over all slots.

An invariant can also check one slot if setup registers it for every slot,
as in
`for i := range slots { s.Invariant(func() bool { return slots[i].n < 2 }) }`.
The functions may capture different values only for the number of the slot
and for pointers into it.

A loop over all slots has to treat them alike. The model accepts one that
runs within a step, so under one lock and without atomics, and does any of
these with values that it computes from the slot of the iteration alone:

- `x = x op t` with `+`, `-`, `*`, `&`, `|` or `^` on integers, or `min` or
  `max`
- `if t > x { x = t }` with any order comparison
- `x = c` with the same `c` everywhere, `x = x || t` or `x = x && t`
- a change of the slot itself
- a failure if a slot has some property
- leaving early with the same result from everywhere, as a search for any
  match does, if the loop does none of the above.

Conditions on the slot can guard all of these, and functions that the loop
calls may not change anything. A loop inside another one may compare the two
counters, as in `if i != j && slots[i] && slots[j]`, to look at every pair.
In any other loop over the slots no states merge. This includes loops that
use another table by position, such as `sum += weights[i] * slots[i]` or
`slots[i].row[i]`,
change a variable through a closure or a method, read a variable that they
change with a call or a conversion, such as `slices.Contains(seen, x)` or
`string(buf)`, keep the position of a match, or range over a function. The same goes for a table whose entries
lead to the slots but hold different data for each. Code that recovers from
a panic sees how far a loop got, so no states merge either if a program that
reads slots by position calls `recover`, or if setup gave every worker
different data, such as a weight.

No states merge for code that reads all slots at once, such as
`string(slots)`, `strings.Join(slots, ",")` or `fmt.Sprint(slots)`, and for
`copy`, `append` or an assignment that writes several slots. `clear(slots)`
and `slots = [3]slot{}` are fine. Appending to a shared slice with the
element type of the slots stops the merging too, since the scan does not
know that the slice is another one. A copy of a struct that holds the slots
reads all of them, also through a pointer, as in `t := *table.Load()`.

The same goes for a comparison with a reference to a slot that setup left in
an atomic or in an error, as in `leader.CompareAndSwap(&slots[id], nil)` or
`errors.Is(err, slots[id].err)`, and for `errors.As` if setup data refers to a
slot.

Symmetry is unavailable, with the reason in `Explain`, for more than 64
workers and for the uses of the index described above.

A search with `Symmetry` tests this while it runs. It swaps the workers of a
state, takes the same step from there and compares the result, for each of
the first 300 states and for a shrinking share of the later ones. It also
tests that a skipped worker has the same state as an explored one. If a test
fails, the search starts again without merging, and `Stats.SymmetryDropped`
tells why. `Search` logs the reason too, and `Explain` gives it from then on.
The second search visits as many states as one without `Symmetry`. Both share
`TimeLimit` and `MaxRuns`, so the result can be incomplete.

This is a test and not a proof. It can miss a difference that only a few
states of a large search show, or one that needs more than two workers to
trade places at once when there are more than three. A dropped reduction does
not mean that the program is wrong. The workers may differ in something that
no check reads.

The test runs for `Lanes` and for a `Group`, with `ReductionDPOR`,
`ReductionPartialOrder`, `Workers` and a recorded graph as well. Two cases
differ.

- After you replace a callback of a compiled machine, such as `Check`, the
  search does not merge states. The new callback can tell the workers apart,
  and the test does not see that.
- A hand-written machine or a generated plan has no workers that the search
  could swap. After a search with `Interchangeable` or `Canonical` passes, it
  walks part of the full graph and compares the states that have one key. The
  walk may take 8 times as many steps as the search did, or 1000 if that is
  more. Between 12,500 and 100,000 steps the factor falls to one. If a limit
  ends this walk, `Complete` is false and `SymmetryDropped` says so. A wrong
  declaration can still pass when few states show it, more often with many
  actors, so run `Verify` on a small version of the machine.

For a compiled program the test costs a small search the most, since it takes
several steps for each one of the search. Searches of 70 to 1700 states took 3
to 17 times as long, which was 6 to 170 milliseconds. For those with 50,000
states or more the share depends on how fast the search itself is. Most took
2 to 54 percent longer, or 0.05 to 0.5 seconds. Workers that only count in
their own slots took 110 percent longer for 52,000 states and 74 percent for
91,000, which was 0.02 seconds.

For a hand-written machine count the steps, since `Resume` can be slow. With 8
actors a search of 990 steps called `Resume` 8,916 times with the test, and one
of 930,240 steps called it 1,860,486 times. With `Interchangeable` half of the
steps of the walk go to swaps of two actors, or 1000 for each swap if that is
more. The test also keeps states, which took the larger search from 34 to 136 MB.

Run `Symmetry` with `Verify` on small inputs first. Verification
replays adjacent swaps on the full graph and uses those swaps to
compare reachable states independently of the sorted key. After a swap
the choice of one of the two workers, or of its slot, corresponds to the
choice of the other.

## Speed and memory

Try `-compiled` when actors do a lot of arithmetic or slice indexing
between scheduling points. Compare the total time for the same search
with and without the flag, including the time to build the test overlay.
In the package from [your first test](first-test.md), time the
interpreted counter both ways. The compiled example in the repository
uses `RunTest`, which builds its own child regardless of this flag.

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
exceeds 64 MiB. The symmetry test of a hand-written machine checks the
limit before each sample step. If it detects an overrun, the result is
incomplete without an error and `SymmetryDropped` tells why. The last
sample step can exceed the limit and still leave `Complete` true. The limit
covers what `StorageBytes` reports, also for steps of that test, but not
the states that the test itself keeps. It excludes compiler data, map
overhead, spare capacity and search bookkeeping. A process can use
considerably more memory.

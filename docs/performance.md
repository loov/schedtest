# Tuning a compiled search

Start with `schedtest.Options{}` and a small case. Record the elapsed
time, `Stats.States` and `Stats.Steps`. Change one option at a time
and check that the search still finishes.

- If many schedules lead to the same result, try [reductions](#reductions).
- If several workers each own a slot, see [indexed slices](#indexed-slices).
- If each step does a lot of computation or the search retains too
  much memory, see [speed and memory](#speed-and-memory).

For limits, checkpoints and options shared with typed machines, see
[search options](search.md).

## Reductions

For small finite examples,
`schedtest.Options{Verify: true}` compares the reached states or failure
with exhaustive execution.

- `schedtest.ReductionEntry` tries independent actor starts in
  registration order. If actors start by taking the same mutex,
  acquisitions still run in every order. For typed snapshots the
  compiler must prove independence. Managed frames track what each
  start reads and restart the search without the reduction if those
  inputs change. See [entry reduction](search.md#equivalent-actors-and-independent-steps)
  for the search options it supports.
- `schedtest.ReductionDynamicOrder` compares successors in both orders.
  Every clock advance clears the sleep set.
- `schedtest.ReductionPartialOrder` skips an ordering when the steps
  have independent effects. For typed snapshots the compiler tracks
  accesses to parts of the snapshot. An unknown access counts as a
  conflict. Managed frames track heap and clock accesses at runtime.
  Probing can cost more than it saves. With `Symmetry` and
  [indexed slices](#indexed-slices), the [managed search](architecture.md#managed-reductions)
  needs cacheable steps, no tracing and an unlimited path count.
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
a lock. The model discards the marks at the next scheduling point.
A read before a write in the same step fails, even through an alias.

The declaration covers the current slice elements. It does not follow
a replacement backing array. Keep scratch storage separate from
`Lanes` and out of invariant checks. No search option is required.

### Indexed slices

For one producer followed by three interchangeable readers, declare
`schedtest.Lanes(s, 1, readers)` at the end of setup. Actor 1 owns
`readers[0]`. Repeat the declaration for each parallel slice.

If the first reader has a special role, leave it out of the group.
With the producer at actor 0 and that reader at actor 1, the remaining
readers start at actor 2. Declare `schedtest.Lanes(s, 2, readers[1:])`.
A captured index of a named `int` type can start at zero or at the
first actor number. A loop that picks the first eligible reader gives
priority to lower indices and breaks symmetry.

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

#### Using the worker index

The model follows the captured index and `a.Index()` through locals,
pointers, fields, conversions, closures, calls and return values.
Use the index in ways that give each worker the same role.

| Expression | Why the workers can trade places |
| --- | --- |
| `slots[id]`, `&slots[id]`, `w.slots[id]` | The worker selects its own element of a slice declared with `Lanes` or `Scratch`. |
| `slots[id : id+1 : id+1]` | Each view has length and capacity one. Omitting the third bound exposes the position through `cap`. |
| `slots[1-id]` for two workers | Each worker selects the other one. A ring of three workers would impose an order. |
| `id >= len(slots)` | The comparison gives the same answer for every worker. |
| `a.Fatalf("worker %d", id)` | The index only changes the failure message. The search reports one of the failures. |

A loop over all slots can skip the worker's own element with `i != id`
if the loop index selects only from `Lanes` or `Scratch` slices.
A panic message can include the index if the program never calls
`recover`.

Use `Explain` to find the line that prevents symmetry. Common causes
include testing `id == 0`, comparing `&slots[id]` with `&slots[0]`,
using the index in an undeclared slice, array, string or map, and
keying a map by `&slots[id]`. The analysis also rejects changing the
index or passing it through a channel, a map, an interface such as
the argument of `fmt.Println`, or a call it cannot follow, such as
`strconv.Itoa`. Avoid passing it to `defer` in a function a timer or
another actor can run.

#### When a worker stays in place

An outside reference pins a worker for as long as it can identify
that worker. The other workers can still trade places. For example,
a worker stays in place while

- shared memory, a channel, a timer callback or another actor holds
  `&slots[id]`, the worker's `*schedtest.Actor`, a reference to its
  `Scratch` element or a pointer to its setup data
- another actor still needs the index it selected with `Choose`
- a shared closure captures the index, or another actor runs that
  closure
- a table entry that identifies the worker differs from its setup
  value.

Workers can refer to their own data freely. Setup might create a
counter, a context or a channel for each worker. The model compares
the initial data and subsequent changes when deciding which workers
can trade places. Different initial weights distinguish workers even
if the weights happen to equal their indices. If code can extend a
slice, the comparison includes elements up to its capacity.

#### Checking all slots

A test of `slots[0].ready` singles out the first worker. Saving
`slots[0]` or `slices.Clone(slots)` across a step also exposes the
order. So does storing the value in shared memory or choosing the slot
with a shared turn counter. In these cases the search cannot merge
states by symmetry.

To check a property of each slot, register the same invariant for
every position. Only the slot number and pointers into the slot can
differ between closures.

`for i := range slots { s.Invariant(func() bool { return slots[i].n < 2 }) }`

A loop can also check all slots in a single step. Keep scheduling
points such as atomic operations outside the loop. Compute `t` from
the current slot alone. The model recognizes these operations.

- Accumulate integers with `+`, `-`, `*`, `&`, `|` or `^`.
- Take a minimum or maximum, including comparisons such as
  `if t > x { x = t }`.
- Assign the same constant, or combine booleans with `x = x || t`
  or `x = x && t`.
- Update the current slot or report a failure based on its value.
- Return the same result for any match, provided the loop performs
  none of the other operations above.

A condition on the current slot can guard an operation. Helpers must
be read-only. Nested loops can compare indices to check every pair,
as in `i != j && slots[i] && slots[j]`.

Other loop shapes disable merging. Examples include keeping the index
of a match, ranging over a function, consulting another table by
position (`weights[i] * slots[i]`), or indexing a row with the same
counter (`slots[i].row[i]`). The analysis also rejects writes through
closures or methods and reads of changing data through calls or
conversions such as `slices.Contains(seen, x)` or `string(buf)`.
A table that points to slots but holds different data at each position
can reveal the order. So can `recover` after a panic partway through
a scan.

Bulk reads such as `string(slots)`, `strings.Join(slots, ",")`,
`fmt.Sprint(slots)` and copying a struct containing the slots reveal
their order. Bulk writes with `copy`, `append` or assignment can
also break symmetry. Clearing every element with `clear(slots)` or
`slots = [3]slot{}` is safe. Appending to a shared slice of the same
element type can disable merging even if the slices are distinct.

The analysis checks references that setup leaves in atomics and
errors, too. Examples that prevent merging include
`leader.CompareAndSwap(&slots[id], nil)`, `errors.Is(err, slots[id].err)`
and `errors.As` when setup data refers to a slot.

### Checking symmetry

Start with `Symmetry` and `Verify` on small inputs. Verification
replays adjacent swaps on the full graph and compares reachable
states independently of the sorted key. Use `Explain` to see why
workers cannot trade places. Indexed symmetry supports up to 64 workers.

During a managed search, the [checker](architecture.md#how-the-search-checks-symmetry)
swaps workers and compares the effects of the same step. It checks
the first 300 states and a decreasing fraction of later states.
This covers `Lanes` and `Group`, including searches with DPOR,
partial order, multiple workers or a recorded graph. Replacing a
callback such as `Check` can invalidate the analysis. In that case
the managed search skips symmetry.

If a check fails, the search retries without symmetry.
`Stats.SymmetryDropped` gives the reason. Both attempts share
`TimeLimit` and `MaxRuns`, so the result can be incomplete.

Typed and handwritten machines can also declare symmetry through
`Interchangeable` or `Canonical`. After a successful search they
sample the full graph and compare states that share a key. The
sample budget starts at eight times the search's step count, with a
minimum of 1,000. It stays at 100,000 between 12,500 and 100,000
search steps, then matches the search step count. If a limit cuts
the check short, `Complete` is false and `SymmetryDropped` says why.

Sampling calls `Resume` and retains states. It can miss a difference
that occurs rarely or requires moving several workers at once.

## Speed and memory

[Run](compiled.md) builds a child test binary
when no matching cached binary exists. In the package from
[your first test](first-test.md), use a fresh cache directory for the
first command and reuse it for the second. `-out=` leaves no report
to overwrite if the test fails.

```sh
go install github.com/loov/schedtest/cmd/schedtest
export SCHEDTEST_SSA_CACHE="$(mktemp -d)"
time schedtest explore -out= -run '^TestCounter$' .
time schedtest explore -out= -run '^TestCounter$' .
```

Both commands can reuse the Go build cache. For search time alone,
use [RunBenchmark](compiled.md#running-benchmarks).
Compile the machine inside the callback before `b.Loop()`.
Run the [histogram benchmark](../examples/indexed/indexed_test.go)
from the repository root to compare three search options.

```sh
go test ./examples/indexed -run '^$' -bench '^BenchmarkLatency$' -benchmem
```

In an indexed symmetry search, workers serialize access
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

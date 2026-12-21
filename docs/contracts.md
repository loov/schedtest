# Contracts in the implementation

Status: the interpreter checks `requires`, `ensures`, `assert`,
`invariant` and declared lock order, with `old` and the lock state
methods. The [plan](#plan) notes what each step leaves out.

Production code can state what it expects and what it guarantees in
comment directives next to the code. The interpreter checks them in
every schedule it explores, without extra test code. Outside schedtest
the directives are plain comments. They add no cost and change no
behavior.

```go
//schedtest:invariant q.valid()
type Queue struct {
	mu    sync.Mutex
	items []int
	cap   int
}

func (q *Queue) valid() bool { return len(q.items) <= q.cap }

//schedtest:requires v >= 0
//schedtest:requires !q.mu.Held()
//schedtest:ensures ok == (n < q.cap)
func (q *Queue) TryPut(v int) (n int, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n = len(q.items)
	if n >= q.cap {
		return n, false
	}
	q.items = append(q.items, v)
	//schedtest:assert len(q.items) == old(len(q.items)) + 1
	return n, true
}
```

## Directives

| Directive | Placed on | Checked | A failure blames |
| --- | --- | --- | --- |
| `requires E` | A function or method | At entry | The caller |
| `ensures E` | A function or method | After a normal return, once the defers have run, before another actor runs | The function |
| `assert E` | Its own line in a function body | When control reaches that line | The function |
| `invariant E` | A type declaration | Whenever an object of the type is shared and at rest | The type, with the path to the object |

Each directive holds one Go expression of type `bool`. When a function
has several directives, all of them must hold, and a failure names the
one that did not. Put long conditions in a helper method.

## Expressions

An expression is type-checked in the scope of what it is attached to.
`requires` and `ensures` see the receiver, the parameters, the named
results and the package. `assert` sees the variables in scope at its
line. `invariant` sees a receiver named after the first letter of the
type, lowercased, and the package.

In `ensures`, a parameter means its value at entry and a result means
its final value. A contract that mentions a result needs a named
result.

`old(x)` is the value of `x` at an earlier moment, copied then.

- In `ensures` it is the value at entry.
- In `assert`, if the function holds a lock it took itself, it is the
  value when the most recent such lock was taken. That is the nearest
  `Lock` or `RLock` before the assert on every path, with no unlock of
  the same mutex in between. A deferred unlock does not count until the
  function returns.
- `Cond.Wait` releases its lock and takes it again, so it counts as
  taking the lock. The same goes for a `for` loop whose body is only the
  `Wait`. The value is the one after the loop, even when the loop did
  not wait.
- Otherwise it is the value at entry.

When paths to an `assert` hold locks taken at different places, `old`
is a load error. A loop that unlocks and locks again after the assert,
and an `if mu.TryLock()` around it, both have such paths. A branch that
unlocks and then returns does not reach the assert and is fine.

`x` must copy completely: a number, bool or string, or a struct or
array made only of those. Use `old(len(s))` or `old(s[i])` instead of
`old(s)`.

Contracts on generic functions are allowed. Interface methods and
function literals cannot carry contracts.

## Lock state

Contracts can call these methods on synchronization values, although
the types do not declare them.

| Type | Method | Meaning |
| --- | --- | --- |
| `sync.Mutex` | `Held() bool` | The current actor holds it |
| | `Locked() bool` | Some actor holds it |
| `sync.RWMutex` | `Held() bool` | The current actor holds the write lock |
| | `RHeld() bool` | The current actor holds a read lock |
| | `Locked() bool` | Some actor holds the write lock |
| | `Readers() int` | The number of read locks held |
| `sync.WaitGroup` | `Count() int` | The counter |
| `sync.Once` | `Done() bool` | `Do` has finished |
| `sync.Cond` | `Waiters() int` | The number of actors parked in `Wait` |

The holder of a mutex is the actor whose `Lock` last succeeded, until
some actor unlocks it. `Held` and `RHeld` need a current actor, so an
`invariant` cannot use them. A real method of the same name, including
a promoted one, takes precedence. Channels, atomics and contexts need
nothing extra: use `len(ch)`, `x.Load()` and `ctx.Err()`.

## Evaluation

A contract runs in one atomic step and cannot affect the program.

- `Lock` and `Unlock` inside contract code do nothing, so a helper such
  as `q.Len()` that takes the mutex still works.
- Contract reads are not data races. The search still counts them as
  reads when it decides which steps are independent.
- Contract code may allocate. It must not write memory that existed
  before it ran, use a channel, wait on a `Cond` or start a goroutine.
- Calls made by contract code do not check contracts. Every other call
  does, including a method calling another method of the same type.

## Invariants

An invariant covers each object of its type that is reachable from
shared state once setup has finished: values captured by actors and
fields of shared objects. An object that is still local, such as one
half built inside `NewQueue`, is not checked. An invariant the
interpreter cannot run, such as one with floating-point arithmetic,
rejects only scenarios that can hold a value of its type.

An object is at rest when no actor holds one of its own `sync.Mutex` or
`sync.RWMutex` fields. An object without such a field is at rest after
every step. Invariants are checked after setup and after each step that
leaves a shared object at rest. An object that setup leaves broken fails
compilation. `Cond.Wait` releases its lock, so an invariant must hold
at every `Wait`.

## Panics

`ensures` is checked on a normal return, including one after `recover`,
and skipped when the call panics or calls `runtime.Goexit`. An `assert`
runs only when control reaches it. Invariants are still checked when a
deferred unlock releases a lock during a panic.

## Load errors

The model rejects a program when:

- an expression does not parse, does not type-check or is not a `bool`;
- contract code writes existing memory, uses a channel, waits or starts
  a goroutine;
- `old` is applied to a value that does not copy completely;
- an `assert` is not on its own line inside a function body, cannot be
  reached, or its `old` depends on which path reached it;
- `ensures` or `requires` appears inside a body, or `assert` on a
  function;
- `Held` or `RHeld` appears in an `invariant`;
- a function-level `ensures` of a function that unlocks reads fields
  guarded by a lock. Use an `assert` inside the critical section or an
  `invariant` instead.

## Reports

A failure names the directive, its expression and source position, the
actor and the step. A failed `requires` also names the caller's line. A
failed invariant names the path to the object, such as
`world.queues[1]`. The schedule replays like any other failure.

## Implementation

The loader finds directives by comment position, parses each expression
with `go/parser.ParseExpr` and turns it into a function in a generated
file of the same package:

```go
func schedtest_TryPut_requires1(q *Queue, v int) bool { return v >= 0 }
func schedtest_TryPut_ensures1(q *Queue, v, n int, ok bool) bool { return ok == (n < q.cap) }
```

Before type checking, a call to one of the lock state methods whose
receiver is a `sync` type without a real method of that name becomes a
call to an intrinsic, such as `schedtest_mutexHeld(&q.mu)`. An `assert`
becomes a call on its own line, so line numbers do not move. The SSA
build, the read-only analysis and race tracking then treat contracts
like any other code. Values for `old` live in the frame, only for the
expressions that use them.

## Lock order

A deadlock between two mutexes needs a schedule that interleaves both
acquisitions. A bounded search can miss it, and a missed deadlock
shows up later in production. Lock order catches the cause directly.

```go
//schedtest:lockorder Ledger.mu < Account.mu
//schedtest:lockorder Account.mu by id
```

The first line says an actor that holds a `Ledger.mu` and an
`Account.mu` took the ledger lock first. A chain such as
`A.mu < B.mu < C.mu` orders each neighbor and, through them, A before
C. The second line orders two locks of the same field by the integer
`id` field of their owners, lowest first. A lock class is a type of the
package and its mutex field. The directive goes at package level in any
file of that package.

The interpreter records, for each actor, the locks it holds. When it
acquires a lock while holding another, the pair must agree with a
declared order. Without a declaration, the pair becomes an edge between
the two classes. When the search finishes, a cycle in those edges
fails the test with both acquisition sites, even if no explored
schedule deadlocked. A lock taken while holding another of the same
class needs a `by` order.

The [lock order example](../examples/lockorder/README.md) shows both
forms on a bank and its accounts.

`RLock` takes part like `Lock`, because a waiting writer blocks later
readers. `TryLock` adds no edge, because it never blocks. `Cond.Wait`
reacquires its lock while the actor may hold others, so the reacquire
counts as an acquisition.

## Plan

1. `requires` and `ensures` without `old`. Done. A receiver needs a
   name for `ensures`, because the check is a method called on it.
2. The lock state methods. Done. Tracking holders keeps lock owners
   in the saved state, so the interpreter does it only when a contract
   calls `Held` or `RHeld`.
3. `assert` statements. Done. The Go compiler sees an assert as a
   comment, so a variable that only an assert reads is still "declared
   and not used".
4. `old` and named results. Done. In `ensures`, the type of `x` must be
   one the file can spell, so a type from a package the file does not
   import is a load error. A lock taken through a helper such as
   `q.lock()` is not recognized, so an assert after it saves `old` on
   entry.
5. `invariant` on types. Done for values that setup allocates, including
   values nested in their fields and arrays. Values that actors
   allocate later and generic types are not checked yet.
6. Rejecting a function-level `ensures` that reads lock-guarded fields.
   Done. A field counts as guarded when an assignment in the package
   writes it and its struct holds a mutex, and the check applies only to
   functions that unlock. A helper whose caller holds the lock may read
   guarded fields in `ensures`.
7. Lock order. Done for declared orders: taking a lock against them
   fails the actor at once, so the failure replays like any other.
   Inferring cycles from undeclared pairs across a search is not done.
   Its edges would come from other paths, so the failing path would not
   reproduce on its own.

[Evaluation](#evaluation) is not done yet. `requires`, `ensures` and
`assert` run as ordinary code in the actor's step, so a helper they call
that takes a lock really takes it, and contract reads count as data
races. Invariants run in the read-only mode of `Scenario.Invariant`, so
they cannot allocate.

The generated runner can emit the same contract functions later.
`Held` needs an owner in its lock state. The native runner cannot read
comments at run time and stays out. A per-function `maintains`, which
holds at entry, at each lock release and at return, waits for a case
that `invariant` does not cover.

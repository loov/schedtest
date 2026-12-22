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
type, lowercased, and the package. The receiver hides a package-level
name spelled the same.

In `ensures`, a parameter means its value at entry and a result means
its final value. A contract that mentions a result needs a named
result.

`old(x)` is the value of `x` at an earlier moment, copied then.

- In `ensures` it is the value at entry.
- In `assert`, if the function holds a lock it took itself, it is the
  value when the most recent such lock was taken. That is the nearest
  `Lock` or `RLock` before the assert on every path, with no unlock of
  the same mutex in between. A deferred unlock does not count until the
  function returns. Each `RLock` of one mutex needs its own `RUnlock`.
- The variables and fields in `q.mu` say which mutex it is. After an
  assignment to one of them, such as `q = q.next`, the same words mean
  another mutex, and the lock taken before stays held. After `next := q`
  under the lock, `next.mu` means that mutex too.
- A call can change a field too. In `l.cur.mu`, that is every call that
  leads to an assignment to `cur` in the package. A call of a function
  value or an interface method counts as one that can run any code of
  the package. A function of another package counts as one too, unless
  it gets only numbers, bools and strings. Other actors can change `cur`
  during a channel operation, a `Wait`, or after an unlock of a lock
  taken before `l.cur.mu`. Building a `list{cur: q}` assigns nothing.
- A call in the expression, such as `s.shard(key).mu`, counts as
  returning the same value for the same arguments.
- A type of the program with the methods of `sync.Locker` counts as a
  mutex. A method of another name or signature that takes a lock does
  not, see the [plan](#plan).
- `Cond.Wait` releases its lock and takes it again, so it counts as
  taking the lock. The same goes for a `for` loop whose body is only the
  `Wait`. The value is the one after the loop, even when the loop did
  not wait. A `Cond` can also wait under a lock of the caller, so `old` is
  a load error when the function waits, releases its own locks and then
  asserts without one.
- Otherwise it is the value at entry.

When paths to an `assert` hold locks taken at different places, `old`
is a load error. A loop that unlocks and locks again after the assert,
and an `if mu.TryLock()` around it, both have such paths. A branch that
unlocks and then returns does not reach the assert and is fine. Loops,
labels, `goto` and `fallthrough` count as the paths they are.

A condition can go either way, except when the path tested the same one
before and nothing it reads can have changed since. So `if q != to {
to.mu.Lock() }` and a later `if q != to { to.mu.Unlock() }` belong
together. That also goes for the cases of two `switch` statements, and
for `!c`, `a != b` and `b == a`, but not for a condition with a call.

`old` is also a load error when nothing tells which lock an unlock
releases and the value depends on it. That happens for `r := q;
q.mu.Lock(); r.mu.Unlock()`, which releases the lock by another name, and
for an unlock after an assignment to `q`. A pointer, an interface and an
element of a slice can each be a mutex that has another name. The unlock in
`q.mu.Lock(); if q != to { to.mu.Lock() }; to.mu.Unlock()` is an error
too, since it releases `q.mu` when `q == to`.

The analysis does not follow function literals or method values such as
`q.mu.Unlock`. When one that contains a lock or unlock call can run before
the assert, because the function calls it or passes it to a call, `old` is
a load error until the function takes a lock of its own after it. That
includes a literal that releases every lock it takes. One that the
function defers, returns or only stores is fine, and so is one that runs
on another goroutine, as with `go`, `WaitGroup.Go` or `time.AfterFunc`.

The value is saved right after the lock, where each variable in `x` must
be the one that the `assert` sees. The place needs a lock call that is a
statement of its own, in a block around the `assert`. A lock taken in a
nested block or in a function literal is a load error, and so is a `goto`
that jumps over the lock to a label later in the same block.

An `assert` saves `x` on every call that gets to the lock, or on every
call when the value is the one at entry, also when that call never
reaches the assert. A failed `requires` stops the call first. `x` must be
safe to evaluate at that point. For an `assert` that runs only when `xs`
has elements, `old(xs[0])` still fails the run when `xs` is empty. Save
`old(len(xs))` or call a helper that checks the length instead.

`x` must copy completely: a number, bool or string, or a struct or
array made only of those. Use `old(len(s))` or `old(s[i])` instead of
`old(s)`.

Contracts on generic functions are allowed. Interface methods and
function literals cannot carry `requires` or `ensures`. An `assert` works
inside a literal, where `old` without a lock is the value when the
literal starts.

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
`invariant` cannot use them. One that asks through the contract of a
helper fails the run with that message, and so does a
`Scenario.Invariant`. A real method of the same name, including
a promoted one, takes precedence. Channels, atomics and contexts need
nothing extra: use `len(ch)`, `x.Load()` and `ctx.Err()`.

## Evaluation

`requires`, `ensures`, `assert` and the values that `old` saves run
inside the step of the actor that reaches them. No other actor runs in
between, and the contract cannot affect the program.

- `Lock`, `RLock` and their unlocks do nothing inside contract code, so
  a helper such as `q.Len()` that takes the mutex works, also while the
  caller holds it. `TryLock` reports whether it would succeed. When
  another actor holds the lock, the contract still reads what the lock
  guards, so do not call such a helper without the lock.
- With `SharedMemory`, the reads of a contract are not steps of their
  own. The search still counts them as reads when it decides which steps
  are independent.
- An `ensures` that names a result takes its address. With `SharedMemory`,
  the function's own reads and writes of that result then become steps,
  as for any variable whose address is taken. That adds schedules to
  explore and changes the step numbers of a replay, but no outcome,
  since no other actor can reach the result.
- Contract code may allocate and write what it allocated. Writing older
  memory, sending or receiving on a channel, waiting, starting a
  goroutine and using a timer all fail the run when control reaches
  them, with a message such as `contract changed shared state`.
- A panic in contract code fails the run, even when the program would
  recover it.
- Calls made by contract code do not check contracts. Every other call
  does, including a method calling another method of the same type. An
  `assert` whose `old` value has a type that the file cannot name still
  saves that value.

An `invariant` runs after the step, in the read-only mode of
`Scenario.Invariant`. It follows the same rules, except that it cannot
allocate or call a helper that takes a lock, and the calls it makes do
check their contracts.

## Invariants

An invariant covers each object of its type that setup allocated,
including objects stored in the fields and arrays of others. That takes
in temporary objects that nothing refers to once setup ends, so a value
that setup breaks and drops still fails compilation. It does not cover
an object that an actor allocates later, nor a value stored as such in a
map, a channel or an interface, which holds a copy rather than the
object. Store a pointer there to have the object checked. A struct that
embeds a type with an invariant gets no check of its own. The embedded
value is checked when its own mutexes are free. An invariant the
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

- a `//schedtest:` comment has an unknown name, or a space stands between
  the slashes and a known one, or a directive is written on a line of a
  `/* */` comment;
- an expression does not parse, does not type-check or is not a `bool`;
- `old` is applied to a value that does not copy completely;
- an `assert` is not on its own line inside a function body, or its `old`
  depends on which path reached it;
- control never reaches an `assert`, because it follows a statement such as
  a `return`, a `panic` or a `for` without condition and `break`, and no
  `goto` leads past that statement;
- `ensures` or `requires` appears inside a body, or `assert` on a
  function;
- `Held` or `RHeld` appears in an `invariant`;
- a lock state method is called on a mutex without an address, such as
  `get().mu.Locked()`;
- an `invariant` is on a generic type, a pointer or interface type, a type
  named `_`, a type declared inside a function, or an alias of a type that
  cannot have methods in the package;
- a type and an alias of it both have an `invariant`;
- a `lockorder` names something other than a mutex field of a struct type,
  or one instance of a generic type;
- two `lockorder` directives order one lock class by different fields;
- a function-level `ensures` of a function that unlocks reads fields
  guarded by a lock. Use an `assert` inside the critical section or an
  `invariant` instead.

A field counts as guarded when an assignment in the package writes it
and a struct value around it holds a mutex or a pointer to one, so
`c.stats.n` is guarded when `c` has one. In `cursor{in *list; at int}`,
where `list` embeds a mutex, that mutex guards the list and not `at`.
The check looks at the fields that the `ensures` names, not at those
that its helpers read. Each pointer, slice or map on the way counts as a
field of its own, so `c.cur.id` also reads `c.cur`. A function that does
not unlock, such as a helper whose caller holds the lock, may read
guarded fields. An unlock in a function literal counts, except in one
that runs on another goroutine or that the function returns.

## Reports

A failure names the kind of contract, its expression and source
position, the actor and the step. A failed `requires` also names the
caller's line, and a failed invariant names the object, such as
`world.queues[1]`. The schedule replays like any other failure.

```text
requires failed at queue.go:12: Queue.TryPut requires v >= 0, called from queue_test.go:20 TestQueue
```

## Implementation

The loader finds directives by comment position, parses each expression
with `go/parser.ParseExpr` and adds it to the source before the type
check, `requires` and `assert` in place and `ensures` as a deferred
method or function:

```go
func (q *Queue) TryPut(v int) (n int, ok bool) {
	if schedtest_contractBegin() {
		schedtest_contract(v >= 0, "requires failed at ...", true)
	}
	defer q.schedtest_ensures1(v, &n, &ok)
	...
}
```

Before type checking, a call to one of the lock state methods whose
receiver is a `sync` type without a real method of that name becomes a
call to an intrinsic, such as `schedtest_Held(&q.mu)`. All of it goes on
existing lines, so line numbers do not move. The SSA build and the
analysis then treat contracts like any other code. Between
`schedtest_contractBegin` and `schedtest_contract` the interpreter is
read-only. Values for `old` live in the frame, only for the expressions
that use them.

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
`id` field of their owners, lowest first. The directive goes at package
level in any file of the package that declares the types.

A lock class is a struct type declared at package level and its mutex
field. A type declared inside a function has no class, even when it has
the name of an ordered type. All instances of a generic type share one
class, so name the type without type parameters. An alias stands for the
type it names, which can be in another package.

The interpreter records, for each actor, the locks it holds. When an
actor acquires a lock against a declared order, the run fails at once
with the position of the acquisition, even if no explored schedule
deadlocks. A pair of locks without a declared order is not checked.

The [lock order example](../examples/lockorder/README.md) shows both
forms on a bank and its accounts.

`RLock` takes part like `Lock`, because a waiting writer blocks later
readers. `TryLock` may break the order, because it never blocks. The lock
it takes counts as held for the locks that follow. `Cond.Wait`
reacquires its lock while the actor may hold others, so the reacquire
counts as an acquisition.

## Plan

1. `requires` and `ensures` without `old`. Done. A receiver needs a
   name for `ensures`, because the check is a method called on it.
2. The lock state methods. Done. Tracking holders keeps lock owners
   in the saved state, so the interpreter does it only when a contract
   calls `Held` or `RHeld`, or a package declares a lock order.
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
   Done.
7. Lock order. Done for declared orders: taking a lock against them
   fails the actor at once, so the failure replays like any other.
   Pairs without a declared order could become edges between the two
   classes, and a cycle in those edges at the end of a search would fail
   the test. That is not done. The edges would come from other paths, so
   the failing path would not reproduce on its own.
8. The read-only [evaluation](#evaluation) of contracts. Done for
   `requires`, `ensures` and `assert`. Letting an `invariant` allocate and
   call helpers that take locks is not done.

The generated runner can emit the same contract functions later.
`Held` needs an owner in its lock state. The native runner cannot read
comments at run time and stays out. A per-function `maintains`, which
holds at entry, at each lock release and at return, waits for a case
that `invariant` does not cover.

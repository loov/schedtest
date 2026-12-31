# Contracts in the implementation

Write preconditions, postconditions and invariants as comments beside
the declarations they describe. [schedtest.Run](compiled.md) checks
them in each schedule the model explores. The [native runner](goroutines.md)
and production builds ignore them.

This queue requires a nonnegative input. On return, `ok` must say
whether the queue had room when the caller held its lock.

```go
package queue

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

//schedtest:invariant q.valid()
type Queue struct {
	mu    sync.Mutex
	ready *sync.Cond
	items []int
	cap   int
}

func NewQueue(capacity int) *Queue {
	q := &Queue{cap: capacity}
	q.ready = sync.NewCond(&q.mu)
	return q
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
	//schedtest:snapshot before = len(q.items)
	q.items = append(q.items, v)
	q.ready.Signal()
	//schedtest:assert len(q.items) == before+1
	return n, true
}

func (q *Queue) Take() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 {
		q.ready.Wait()
	}
	//schedtest:snapshot before = len(q.items)
	v := q.items[0]
	q.items = q.items[1:]
	//schedtest:assert len(q.items) == before-1
	return v
}

func TestQueue(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) {
			q := NewQueue(1)
			s.Go("put", func(*schedtest.Actor) { q.TryPut(42) })
			s.Go("take", func(a *schedtest.Actor) {
				if q.Take() != 42 {
					a.Fatal("wrong item")
				}
			})
		}, schedtest.Options{})
	})
}
```

## Directives

| Directive | Placed on | Checked | A failure blames |
| --- | --- | --- | --- |
| `requires E` | A function or method | At entry | The caller |
| `ensures E` | A function or method | After a normal return, once the defers have run | The function |
| `assert E` | Its own line in a function body | When control reaches that line | The function |
| `invariant E` | A type declaration | Whenever an object of the type is shared and at rest | The type, with the path to the object |

A `snapshot` checks nothing. It [saves a value](#snapshots) for the
directives after it.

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

In `ensures`, `old(x)` is the value of `x` at entry. The function computes
it there, so `x` must be safe to evaluate then, and a panic in it fails the
run. `x` must copy completely: a number, bool or string, or a struct or
array made only of those. Use `old(len(s))` or `old(s[i])` instead of
`old(s)`. In any other directive, `old` is a name like any other. An
`assert` compares with a [snapshot](#snapshots) instead.

Contracts on generic functions are allowed. Interface methods and
function literals cannot carry `requires` or `ensures`. An `assert` works
inside a literal.

## Contracts in other modules

Contracts hold for the types and functions of any package that the
scenario package imports, directly or through others, whatever its module.
This includes modules from a `replace` directive or a `go.work` file and
those in the module cache. The model loads such a package from source,
so a scenario can also call its functions. The functions of packages
without contracts in other modules still need a
[replacement](model.md). A package that has contracts and uses cgo is a
load error. The model does not read contracts in the standard
library.

A directive with an unknown name or in the wrong form is an error in those
modules too.

## Snapshots

A snapshot names the value that an expression has at its line, so that
a later directive can compare with it.

```go
func (c *Counter) Add(k int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	//schedtest:snapshot before = c.n
	c.n += k
	//schedtest:assert c.n == before+k
}
```

The function computes the expression each time control passes the line.
In [the queue example](#contracts-in-the-implementation), `Take` saves
the length after the wait loop. Another actor can change the queue
while `Wait` has released the lock.

The name works like a variable that Go code declares at that line. Later
directives of the same block see it, as do those in the blocks and
function literals inside, and each pass of a loop has its own. The program
cannot use it. `ensures` cannot either, since it belongs to the function
and not to a place in the body. Use `old` there.

An expression can use earlier snapshots. Its value must copy completely,
as for `old`. A value of a type parameter does when each type that its
constraint allows does. A panic in the expression fails the run at the line
of the snapshot.

The model keeps the value in the state as long as it would keep a
variable, until control passes the last directive that uses it. A function
literal that uses the name keeps the value for as long as the program can
reach the literal.

A directive inside a function literal that names a variable of the function
around it captures the variable, as any other code in the literal does. If
nothing else captures it, the directive moves it to the heap. With
`SharedMemory` the function's own reads and writes of it then become steps,
which adds states, but changes no outcome.

## Lock state

Contracts can call these methods on synchronization values, although
the types do not declare them. The generated calls use generics, so
the module containing the contract must declare `go 1.18` or later.
This also applies to contracts in dependencies.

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
some actor unlocks it. When an actor releases a read lock that it does not
hold, any other reader may lose its own, because Go does not say whose it
was. `Held` and `RHeld` need a current actor, so an
`invariant` cannot use them. One that asks through the contract of a
helper fails the run with that message, and so does a
`Scenario.Invariant`. A real method of the same name, including
a promoted one, takes precedence. Channels, atomics and contexts need
nothing extra: use `len(ch)`, `x.Load()` and `ctx.Err()`.

## Evaluation

`requires`, `ensures`, `assert`, `snapshot` and the values that `old` saves
run as a whole when an actor reaches them. No other actor runs while one of
them does, and the contract cannot affect the program.

- `Lock` and `RLock` wait in contract code while another actor holds the
  lock, so a helper such as `q.Len()` never reads what that actor has half
  changed. When the lock is free, the whole expression runs again from its
  start. The contract takes nothing itself, and its unlocks do nothing.
- A lock that the actor itself holds, for reading or writing, does not make
  its contract wait, so `q.Len()` also works inside the critical section.
  `RLock` does not wait for a writer that is only queued. `TryLock` reports
  whether it would succeed.
- When no actor can go on, and each waits in a contract or for a lock of an
  actor that does, the run fails with `contract blocked at` and the
  position, the lock and its holder, if that one still runs. The program may
  have no deadlock without the contract. Do not call a helper that takes a
  lock where the program itself could not take it. The search does not look
  for all such cases, since taking a lock and running the contract after it
  is one step. If an actor waits for anything else, such as a channel, the
  run fails with a deadlock.
- In `Scenario.Can`, a contract that meets a held lock makes `Can` report
  false, like a `Lock` of the program.
- A contract that waits, or that gets a switch point, ends the step of its
  actor. `Scratch` memory that the actor wrote before is then lost.
- With `SharedMemory`, the reads of a contract are not steps of their
  own. The search still counts them as reads when it decides which steps
  are independent. Each plain access of the program is a step, so when no
  lock guards `c.n`, another actor can write it between a snapshot and the
  `c.n++` that follows.
- A `snapshot` and `old` keep what they read for a later check, so reading
  something that others can change counts as an
  [act](model.md) like the same read in the program: an atomic, `len(ch)`,
  a nil `ctx.Err()`, the state of a lock, what a helper reads under a lock
  that the actor does not hold and, with `SharedMemory`, any
  shared memory. An operation such as `close`, a cancel, `Broadcast` or
  `WaitGroup.Add` later in the step then gets a switch point before it, and
  the check sees what other actors do in between.
- Reads of an `assert`, `requires` or `ensures` are no acts, since nothing
  remains of them once the check holds. A change that another actor could
  make right after the check can as well come before the whole step, and
  the search tries that schedule too.
- A directive that may take a lock, run an atomic operation, a `sync.Map`
  call, `Once.Do` or a `TryLock` gets one switch point before the whole
  expression if the actor has already [acted](model.md) in the step. With
  `SharedMemory` the same goes for one that may load a shared variable or
  store to memory that it allocates. In `mu.Unlock()` followed by
  `assert x.Load() == before`, another actor that waits for `mu` to change
  `x` can come before the check, as with the same `if` in the program. The
  expression then runs without a stop, so `x.Load() == x.Load()` always
  holds. `old` in an `ensures` gets its own switch point when the function
  starts.
- The model decides this before the run, from all the code that a directive
  can reach. That includes the methods of errors that `errors.Is` or
  `fmt.Sprintf` calls, but not the contracts of what it calls, which do not
  run. A call through an interface or a function value counts as one of
  every function of the program that fits.
- No other directive gets a switch point, and the program has none either
  before `len(ch)`, `ctx.Err()` or the state of a lock.
- An `ensures` that names a result takes its address. With `SharedMemory`,
  the function's own reads and writes of that result then become steps,
  as for any variable whose address is taken. That adds schedules to
  explore and changes the step numbers of a replay. The address
  added by the rewrite stays private. Another actor can reach the
  result if the program itself shares its address.
- Contract code may allocate and write what it allocated. Writing older
  memory, sending or receiving on a channel, waiting, starting a
  goroutine and using a timer all fail the run when control reaches
  them, with a message such as `contract changed shared state`.
- A panic in contract code fails the run, even when the program would
  recover it.
- Calls made by contract code do not check contracts. Every other call
  does, including a method calling another method of the same type.

An `invariant` runs after the step, in the read-only mode of
`Scenario.Invariant`. It follows the same rules, except that it cannot
allocate or call a helper that takes a lock, and the calls it makes do
check their contracts.

## Invariants

An invariant covers each object of its type that setup allocated,
including objects stored in the fields and arrays of others. That takes
in temporary objects that nothing refers to once setup ends, so a value
that setup breaks and drops still fails compilation. Objects allocated
privately by a contract check are excluded. The invariant does not cover
an object that an actor allocates later, nor a value stored as such in a
map, a channel or an interface, which holds a copy rather than the
object. Store a pointer there to have the object checked. A struct that
embeds a type with an invariant gets no check of its own. The embedded
value is checked when its own mutexes are free. An invariant the
model cannot run, such as one that calls an unmodeled library,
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

The compiler reports invalid directives at their source locations.

**Syntax and placement**

- Use `//schedtest:` followed by a known directive. Extra slashes,
  `/*schedtest:` and spaces after `//` at a directive site are errors.
  Detached examples in prose can include `// schedtest:ensures n > 0`
  or a line comment quoted inside a block comment.
- Attach `requires` and `ensures` to a function declaration.
  Put `assert` and `snapshot` on separate lines inside a declared
  function. A function literal in a package variable declaration
  cannot contain them.
- Control must be able to reach each assertion and snapshot. An
  unconditional return, panic or infinite loop can make the next
  directive unreachable. A `goto` cannot jump over a snapshot in
  the same block.

**Names and values**

- Conditions must parse, type-check and return a boolean.
- Use `old` and `snapshot` only with values that copy completely.
  The file must import the package that defines a type saved by `old`.
- Give a snapshot a fresh name. A later declaration in the same block
  cannot reuse it. At least one directive must read the snapshot and
  every read must be in scope.
- Package declarations and imports must leave the built-in names
  `bool`, `int` and `string` available to the generated code.

**Invariants and locks**

- An invariant needs a named, package-level type. The compiler rejects
  generic types, pointer and interface types, `_`, and aliases of types
  that cannot have methods in this package. Declare the invariant once,
  on the type or its alias.
- Invariants cannot call `Held` or `RHeld`. Lock state methods require
  an addressable mutex, which rules out `get().mu.Locked()`.
- A `lockorder` must name a mutex field on a struct. It cannot single
  out one instance of a generic type. Use the same ordering field for
  every directive on a lock class.
- If a function unlocks, its `ensures` clause cannot read guarded
  fields. Use an `assert` inside the critical section or an `invariant`.

A field counts as guarded when an assignment in the package writes it
and a struct value around it holds a mutex or a pointer to one, so
`c.stats.n` is guarded when `c` has one. The mutex can be in a struct or
array inside that value. A `sync.Cond` and a slice or map of mutexes count
too. In `cursor{in *list; at int}`, where `list` embeds a mutex, that mutex
guards the list and not `at`. The same goes for the structs in a slice or
map.
A type with a method `Lock`, `Unlock`, `RLock` or `RUnlock` like the one
in `sync` counts as a mutex, even if it has only one of them.
When a type parameter supplies a field type, the check follows it
through generic callers. If any argument supplies a lock, or if the
possible arguments are unknown, the field counts as a mutex. This
includes generic declarations that other packages can instantiate.
A package variable that a function writes counts as guarded too, but only
if the function with the `ensures` releases a lock that a package variable
holds, or may do so. Writes in `init` do not count, except in a function
literal. A lock in an object that the function gets from another package,
such as the receiver of an exported method, counts if a package variable can
lead to an object of the same type. The check does not look for a package
variable that only the lock of some other object guards.
Taking the address of a field counts as a write, even if the pointer only
serves for reads. An address passed directly to a function of `sync/atomic`
is an exception, so an `ensures` can use `atomic.LoadInt64(&c.n)` when no
other code writes `c.n`. Reading `c.n` itself stays an error.
With a pointer field `c.p`, `atomic.AddInt64(c.p, 1)` counts as a write of
`*c.p` in the same way, while `atomic.LoadInt64(c.p)` is safe.
So does passing a slice, map or pointer to a function of another package,
unless the check knows that the function only reads it, as with
`bytes.Equal` or `fmt.Println`. A pointer to a struct then stands for all of
its fields. Comparing a reference or taking the length of a slice is safe
after such a call, since it cannot change the field itself.
The check looks at the fields that the `ensures` names, not at those
that its helpers read. Each pointer, slice or map on the way counts as a
field of its own, so `c.cur.id` also reads `c.cur`. A function that does
not unlock, such as a helper whose caller holds the lock, may read
guarded fields. An unlock in a function literal counts, except in one
that runs on another goroutine or that the function returns. The
check follows callback assignments and arguments across the package.
A callback with no known binding can release a lock. Another package
can supply a callback through an exported variable or an argument, even
to a private method if a helper returns the method as a function value.
A function in another package can also unlock if it gets a mutex, a `sync.Locker`, or
an interface or function that the check cannot trace, through its receiver,
an argument or a field that it can name. Unexported fields of the package
stay out of its reach. The check knows the common packages of the standard
library, such as `fmt`, `io`, `sort` and `sync`. They release a lock only
through a method or function that they call back, for example the `Write`
method of an argument of `fmt.Fprint` or the `New` function of a
`sync.Pool`.
A `Close` through an `io.Closer` that the check cannot trace may release a
lock too. The check trusts values from elsewhere behind the other interfaces
of these packages, such as `error`, `io.Reader`, `io.Writer` and
`context.Context`, and behind any interface that a library gets as an
argument. An unlock in the `Write` method of a type in another package goes
unnoticed.
A writer or handler that the package installs with `log.SetOutput` or
`slog.SetDefault` counts for every call of these packages. The check does
not know what another package installs.
Reads saved by `old` run on entry and need no post-return check.
A package whose assignments connect too many variables, as in `go/types`,
exceeds the limit of the check. The loader then rejects each `ensures`
that reads a field next to a lock, whether or not the function unlocks.

## Reports

A failure names the kind of contract, its expression and source
position, the actor and the step. A failed `requires` also names the
caller's line, and a failed invariant names the object, such as
`world.queues[1]`. The schedule replays like any other failure.

```text
requires failed at queue.go:12: Queue.TryPut requires v >= 0, called from queue_test.go:20 TestQueue
```

## Implementation

The loader imports most packages of other modules from compiler export
data, which has no comments. So it first reads the source of every
dependency outside the standard library, and type-checks those with
contracts from source like the packages of the module.

It finds directives by comment position, parses each expression
with `go/parser.ParseExpr` and adds it to the source before the type
check, `requires` and `assert` in place and `ensures` as a deferred
function, or as a closure when a new function could not name the types
it needs. Passing the receiver as an argument preserves its method set.

```go
func (q *Queue) TryPut(v int) (n int, ok bool) {
	if schedtest_contractBegin(0 != 0) {
		schedtest_contract(v >= 0, "requires failed at ...", 0 == 0, 0 != 0)
	}
	defer schedtest_ensures1(q, v, &n, &ok)
	...
}
```

The flags are comparisons because a program can declare something named
`true`. The first one of `schedtest_contractBegin` says whether the contract
keeps what it reads.

A `snapshot` becomes a variable of its name, so the type checker applies
the scope rules of Go and finds an unused one:

```go
schedtest_snapshotBegin(1); before := c.n; schedtest_snapshotEnd(1)
```

When another contract calls the function, the model continues at the
call with the same number.

The rewrite types each expression on its own first, in the package checked
without contracts. There a call to one of the lock state methods whose
receiver is a `sync` type without a real method of that name becomes a
call to an intrinsic, such as `schedtest_Held(&q.mu)`. An error found there
is reported at its place in the comment. All of the generated code goes on
existing lines, so line numbers do not move. The SSA build and the analysis
then treat contracts like any other code. Between `schedtest_contractBegin`
and `schedtest_contract` the model is read-only. The values of `old`
are arguments of the deferred call, which Go computes at entry.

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

The model records, for each actor, the locks it holds. When an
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

## Limitations

- Go sees an `assert` as a comment. A variable that only an assertion
  reads still triggers a declared-and-unused error.
- A method with `ensures` needs a named receiver so the deferred check
  can save its entry value. The file must be able to name the type of
  each value saved by `old`. See [load errors](#load-errors) for the
  rules on reading lock-guarded fields.
- [Type invariants](#invariants) cover setup allocations, including
  nested fields and arrays. They exclude generic types and objects
  allocated later by actors. Keep invariant helpers free of allocations
  and lock acquisitions.
- [Lock order](#lock-order) checks declared relationships as each actor
  acquires locks. It cannot infer an order from acquisitions on different
  schedules. A reported violation can be replayed on one schedule.

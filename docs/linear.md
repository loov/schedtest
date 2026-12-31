# Testing for linearizability

Could the calls have returned the same results if they had run one
at a time? Linearizability allows overlapping calls to take either
order. If one call finishes before another starts, it must come first.

Take a queue that holds at most one value. Two overlapping `TryPush`
calls can both run, but at most one can succeed. The first push
fills an empty queue. The second must report that the queue was full.
The `linear` package checks every result against a sequential model of
the queue.

For a short example, run `go test ./examples/queue` from the repository
root. The [one-slot queue](../examples/queue/queue_test.go) uses a
buffered channel. The example below tests a queue with a mutex and
a configurable capacity.

Use [scripts](#write-a-script) to generate calls, or
[record the calls yourself](#checking-operation-order) if your scenario
already decides when to make them.

## Write a script

Put calls to `Spec.Check`, `Spec.Compile` and `Spec.Minimize` inside
[schedtest.Run](compiled.md). Use `RunWithVariants`
if `Spec.Model` changes the modeled source.

```go
package queue

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/linear"
)

// Queue is a bounded FIFO queue that is safe for concurrent use.
type Queue struct {
	mu    sync.Mutex
	items []int
	limit int
}

// New returns an empty queue with space for limit values.
func New(limit int) *Queue { return &Queue{limit: limit} }

// TryPush adds v unless the queue is full.
func (q *Queue) TryPush(v int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == q.limit {
		return false
	}
	q.items = append(q.items, v)
	return true
}

// TryPop removes the oldest value unless the queue is empty.
func (q *Queue) TryPop() (int, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return 0, false
	}
	v := q.items[0]
	q.items = q.items[1:]
	return v, true
}

// Call is one queue operation: TryPop when Pop is set, else TryPush(Value).
type Call struct {
	Pop   bool
	Value int
}

// Result is what the operation returned.
type Result struct {
	Value int
	OK    bool
}

// queueModel is the sequential queue that every result must agree with.
type queueModel struct {
	items [4]int
	n     int
	limit int
}

// apply returns the new queue and the result of a single call.
func (m queueModel) apply(c Call) (queueModel, Result) {
	if c.Pop {
		if m.n == 0 {
			return m, Result{}
		}
		v := m.items[0]
		copy(m.items[:], m.items[1:m.n])
		m.n--
		m.items[m.n] = 0
		return m, Result{Value: v, OK: true}
	}
	if m.n == m.limit {
		return m, Result{}
	}
	m.items[m.n] = c.Value
	m.n++
	return m, Result{OK: true}
}

var (
	push1 = Call{Value: 1}
	push2 = Call{Value: 2}
	pop   = Call{Pop: true}
)

var queueSpec = linear.Spec[int, queueModel, Call, Result]{
	Initial: func(limit int) queueModel {
		if limit < 0 || limit > len(queueModel{}.items) {
			panic("queue model supports capacities from 0 to 4")
		}
		return queueModel{limit: limit}
	},
	Step:    queueModel.apply,
	Setup: func(s *schedtest.Scenario, h *schedtest.History[Call, Result], p *linear.Plan[int, Call]) {
		q := New(p.Config)
		linear.Run(s, h, p, func(c Call) Result {
			if c.Pop {
				v, ok := q.TryPop()
				return Result{Value: v, OK: ok}
			}
			return Result{OK: q.TryPush(c.Value)}
		})
	},
}

// TestQueue checks every pair of calls against the one-slot model.
func TestQueue(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		c := linear.Case[int, Call]{
			Config: 1,
			Actors: linear.Repeat(2, 1, push1, push2, pop),
		}
		queueSpec.Check(t, c, schedtest.Options{})
	})
}
```

`linear.Spec[Config, Reference, Input, Output]` names its four types in
that order. Here the configuration is the queue's capacity, the
reference is `queueModel`, the input is a `Call` and the output is its
`Result`. `Initial` and `Setup` receive the same configuration, so the
real queue and the model start alike. `Step` returns the model's next
state and the result the real queue should have produced. It must not
change its arguments. Here the value receiver copies the entire array.
The checker uses every field in the reference state as a map key. Pop
clears the vacated slot so empty queues compare equal regardless of
their previous contents.

The reference state must be comparable. Use an array of comparable
elements for a fixed-size buffer. A slice or map cannot be a field of
the state itself. A pointer can refer to either, but every state must
keep its data immutable. Copy the data before changing it and return a
pointer to the new copy.
Only the implementation in `Setup` runs on the compiled model. A
struct with an operation tag, like `Call`, covers several methods.

Call `linear.Run` once. It schedules an input choice before each call
and records invocation and return around the implementation. In the
case above, each of two actors makes one call and chooses between
pushing 1, pushing 2 and popping. To give actors different calls, list
a script per actor. The first actor below pushes 1 or 2 and then pops.
The second pops once. The actors are named `call0`, `call1` and so on.
Use `m.ActorID("call1")` to look up the second actor. A
`schedtest.Script` can run that actor because it has just one input.
For the first actor, use a numeric schedule to choose the push value.
`linear.Run` uses `Choose`, and `Script.Choose` requires `ChooseNamed`.

```go
c.Actors = []linear.Script[Call]{
	{{push1, push2}, {pop}},
	{{pop}},
}
```

A case supports up to 64 calls and 64 distinct inputs. The configuration
must be comparable and follow the [non-pointer case input rules](model.md#table-tests).
It can include floating-point numbers and unexported fields. Call inputs
and outputs must use the [types the compiled model can record](#checking-operation-order).
A blocked execution can
deadlock before producing a complete history, so choose scripts that
make progress under the object's contract.

## A broken implementation

This `TryPush` checks for room and appends in two separate critical
sections.

<!-- doccheck: replaces, fails -->
```go
func (q *Queue) TryPush(v int) bool {
	q.mu.Lock()
	full := len(q.items) == q.limit
	q.mu.Unlock()
	if full {
		return false
	}

	q.mu.Lock()
	q.items = append(q.items, v)
	q.mu.Unlock()
	return true
}
```

```text
invariant failed: history is not linearizable: after calls [0], no eligible call matches
  call 1 ({Pop:false Value:1}) returned {Value:0 OK:true}, expected {Value:0 OK:false}: [{Start:1 End:4 Input:{Pop:false Value:1} Output:{Value:0 OK:true}} {Start:2 End:3 Input:{Pop:false Value:1} Output:{Value:0 OK:true}}]
```

Both actors push into the empty queue. Each sees room before either
appends, so both calls succeed and the queue ends up holding two values.
The longest valid prefix is `[0]`. Call 0 filled the queue, so call 1
had to return `OK: false`. Call indices start at zero. The timeline
shows where each actor took and released the lock.

## Reducing a failure

`queueSpec.Minimize` runs the case and tries up to 256 smaller cases,
keeping the same violation. It removes actors, calls and input
alternatives. Supply smaller valid configurations and inputs to reduce
capacities, initial contents or payloads. Each trial starts a fresh
search with the given options. If the initial search stops early without
a failure, Minimize returns the original case and an error. Completing
all paths within a requested preemption bound counts as success.
The trials ignore `-schedtest.replay`, so a test that
minimizes a case and then searches the reduced one replays only that
last search.

```go
small, failure := queueSpec.Minimize(c, schedtest.Options{}, linear.Shrink[int, Call]{
	// A smaller queue fills sooner.
	Config: func(limit int) []int {
		if limit > 1 {
			return []int{limit - 1}
		}
		return nil
	},
	// Pushing 1 instead of 2 makes the history easier to read.
	Input: func(c Call) []Call {
		if c == push2 {
			return []Call{push1}
		}
		return nil
	},
})
if failure != nil {
	t.Fatalf("case %+v\n%v", small, failure)
}
```

The returned schedule belongs to the reduced case. The broken queue
requires a switch between checking capacity and appending. The model
can switch at an implicit lock operation there. Native replay cannot
request that switch. To compare the failure with Go, record a scenario
with an explicit `a.Step` at that gap and use its schedule for
[native comparison](replay.md#native-comparison).

To keep the reduced case as a regression test, extract the
`*schedtest.Failure` with `errors.As(failure, &f)` and write a new test
file with
`small.WriteRegression(w, "queue", "TestQueueFailure", "queueSpec", f)`.
The test refers to the package-level `queueSpec`. The writer accepts
booleans, integers, strings, arrays and named structs. It rejects
generic instantiations. Declare named types at package level in one
package. Like
`failure.WriteRegression`, it repeats `Stutter` and `WeakFair` and
returns an error for a progress failure found with `FairActions`.

## Checking operation order

Use `schedtest.CompileLinear` to check a concurrent implementation
against a sequential one. Use `cfg.CompileLinear` to select model settings
or `cfg.CompileLinearCase` to supply a fresh input for each execution.

For example, a counter whose `Add` returns the
new total should return 1 and 2 to two callers, even if the second
caller finishes first.

```go
package counter

import (
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// Counter is a running total that is safe for concurrent use.
type Counter struct{ total atomic.Int64 }

// Add adds delta and returns the new total.
func (c *Counter) Add(delta int64) int64 { return c.total.Add(delta) }

// addSequential is the specification: from a total, Add(delta) leads to
// total+delta and returns it.
func addSequential(total, delta int64) (next, result int64) {
	return total + delta, total + delta
}

// TestCounterLinearizable checks that the two adds return distinct totals.
func TestCounterLinearizable(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.CompileLinear(int64(0), addSequential,
			func(s *schedtest.Scenario, h *schedtest.History[int64, int64]) {
				var c Counter
				s.Group("add", 2, func(*schedtest.Actor) {
					call := h.Begin(1) // about to call Add(1)
					h.End(call, c.Add(1))
				})
			})
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	})
}
```

The history's two types are the input and the output of the call, here
the `delta` and the returned total.

Call `Begin` just before invoking the operation and `End` immediately
after it returns. At each completed execution the checker looks for a
sequential order that produces every recorded result. Overlapping calls
may occur in either order. If a call returned before another began, that
order must hold. The reference step must leave the input state unchanged.

Every call that begins must also end. If an actor recovers a panic of the
operation, or returns early, after `Begin` and before `End`, the search
fails with an error such as `operation 0 (1) started but never ended`. The
checker does not guess whether such a call took effect. Give the result
type a value for a call that failed, record it with `End`, and let the
reference step say when that result is allowed.

Keep histories small. They are part of the state and can prevent merges.
The limit is 64 calls. Recorded values can contain integers, booleans,
strings, arrays and structs with exported fields. For an existing
history, call `schedtest.Linearize` directly.

See the [one-slot queue regression](../internal/modeltest/linear_test.go) for a
poll that misses a completed send and a [native replay](replay.md#native-comparison).

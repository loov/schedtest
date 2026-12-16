# Testing a concurrent object

A concurrent call can overlap another call. Linearizability asks whether
the results match some sequential order that respects calls which already
finished before the next one began.

For example, Swap stores a new value and returns the old one. Two calls
starting from zero can return zero and then the first input. If both
return zero after storing distinct positive values, no order works.

```go
package cell

import (
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/object"
)

func TestSwap(t *testing.T) {
	spec := object.Spec[int32, int32, int32, int32]{
		Initial: func(value int32) int32 { return value },
		Step: func(old, input int32) (int32, int32) { return input, old },
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int32, int32], p *object.Plan[int32, int32]) {
			var cell atomic.Int32
			cell.Store(p.Config)
			object.Run(s, h, p, func(x int32) int32 { return cell.Swap(x) })
		},
	}
	c := object.Case[int32, int32]{Actors: object.Repeat[int32](2, 2, 1, 2)}
	spec.Check(t, c, schedtest.Options{})
}
```

The four types in `Spec` are configuration, reference state, input and
output. `Initial` and `Setup` receive the same configuration. `Step`
must return the next state and expected result without changing its
arguments. Only the implementation in `Setup` runs on the interpreted runner.

Each actor above calls Swap twice, independently choosing 1 or 2 each
time. To vary the available calls by actor, use scripts. The first
actor below chooses 1 or 2, then calls with 3. The second calls once
with 4.

```go
c.Actors = []object.Script[int32]{
	{{1, 2}, {3}},
	{{4}},
}
```

Call `object.Run` once. It schedules an input choice before each call
and records invocation and return around the implementation. Use a
struct with an operation tag for several methods. The case supports
up to 64 calls and 64 distinct inputs. Configuration, inputs and outputs
must use the [types the interpreted runner can record](model.md#checking-operation-order).
A blocked execution can deadlock before producing a complete history.
Choose scripts that make progress under the object's contract.

## A broken implementation

This version loads the old value and stores the new one in two atomic
operations. Each actor makes one call with input 1.

<!-- doccheck: fails -->
```go
package cell

import (
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/object"
)

func TestSplitSwap(t *testing.T) {
	spec := object.Spec[int32, int32, int32, int32]{
		Initial: func(value int32) int32 { return value },
		Step:    func(old, input int32) (int32, int32) { return input, old },
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int32, int32], p *object.Plan[int32, int32]) {
			var cell atomic.Int32
			cell.Store(p.Config)
			object.Run(s, h, p, func(x int32) int32 {
				old := cell.Load()
				cell.Store(x)
				return old
			})
		},
	}
	c := object.Case[int32, int32]{Actors: object.Repeat[int32](2, 1, 1, 2)}
	spec.Check(t, c, schedtest.Options{})
}
```

```text
--- FAIL: TestSplitSwap (0.00s)
    cell_test.go:26: schedtest: path 5: invariant failed at history is not linearizable: after calls [0], no eligible call matches
          call 1 (1) returned 0, expected 1: [{Start:1 End:3 Input:1 Output:0} {Start:2 End:4 Input:1 Output:0}]
```

Both calls load 0 before either stores, so both return 0. Once call 0
returns 0, the cell holds 1 and call 1 should return 1. The failure
lists the longest prefix of calls that does have a sequential order,
here `[0]`, and the eligible call whose result prevents it from
continuing. Call indices start at zero. The timeline below the message
shows the two loads at steps 3 and 6.

## Reducing a failure

`spec.Minimize` runs the case and tries up to 256 smaller cases, keeping
the same violation. It removes actors, calls and input alternatives.
Supply smaller valid configurations and arguments to reduce capacities,
initial contents or payloads. Each trial starts a fresh search with the
given options. Use small bounds if a successful trial would be expensive.

```go
small, failure := spec.Minimize(c, schedtest.Options{}, object.Shrink[int32, int32]{
	Input: func(x int32) []int32 {
		if x > 1 {
			return []int32{1}
		}
		return nil
	},
})
if failure != nil {
	t.Fatalf("case %+v\n%v", small, failure)
}
```

The returned schedule belongs to the reduced case. To compare it with
Go, compile that case with `spec.Compile(small)` and pass the error
to `m.ReplayNative(t, failure)`. Native replay controls input choices
and explicit steps. The runtime can order internal operations differently.

For a package-level specification named swapSpec, save the reduced
case and schedule in a new test file with
`small.WriteRegression(w, "cell", "TestSwapFailure", "swapSpec", f)`.
Use `errors.As(failure, &f)` to extract a `*schedtest.Failure`. The
writer accepts scalar values and named structs in the test package.

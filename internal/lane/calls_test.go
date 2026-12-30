package lane

import (
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestCallIdentity(t *testing.T) {
	f := NewFacts()
	fn := new(ssa.Function)
	one := []*Fact{f.Clean}
	two := []*Fact{f.Intern(Fact{Index: true})}
	first := Call(fn, 1, false, false, one, two)
	if first != Call(fn, 1, false, false, one, two) {
		t.Fatal("unstable context")
	}
	for _, other := range []Context{
		Call(new(ssa.Function), 1, false, false, one, two),
		Call(fn, 2, false, false, one, two),
		Call(fn, 1, true, false, one, two),
		Call(fn, 1, false, true, one, two),
		Call(fn, 1, false, false, two, one),
		Call(fn, 1, false, false, nil, []*Fact{one[0], two[0]}),
		Call(fn, 1, false, false, one, []*Fact{nil}),
	} {
		if first == other {
			t.Fatal("distinct calls share a context")
		}
	}
}

// The first call of B sees an empty result for A. When A discovers
// that it can park, B must be recomputed with that information.
func TestMutualRecursion(t *testing.T) {
	var calls Calls
	calls.BeginPass()
	a, b := Context{Function: new(ssa.Function)}, Context{Function: new(ssa.Function)}
	visits := 0
	never := func() Summary { t.Fatal("unexpected evaluation"); return Summary{} }
	result, ok := calls.Resolve(a, 0, func() Summary {
		next, _ := calls.Resolve(b, 1, func() Summary {
			visits++
			prev, _ := calls.Resolve(a, 2, never)
			return Summary{Acts: prev.Parks}
		})
		return Summary{Parks: true, Acts: next.Acts}
	})
	if !ok || result != (Summary{Parks: true, Acts: true}) || visits != 3 {
		t.Fatal(result, ok, visits)
	}
	if got, ok := calls.Resolve(b, 0, never); !ok || !got.Acts {
		t.Fatal("stale dependent", got)
	}
}

func TestCallBudgets(t *testing.T) {
	var calls Calls
	calls.BeginPass()
	a := Context{Function: new(ssa.Function)}
	never := func() Summary { t.Fatal("unexpected evaluation"); return Summary{} }
	if _, ok := calls.Resolve(a, 0, func() Summary {
		prev, _ := calls.Resolve(a, 1, never)
		return Summary{Parks: !prev.Parks}
	}); ok {
		t.Fatal("oscillation converged")
	}
	if _, ok := calls.Resolve(a, 0, never); ok {
		t.Fatal("published incomplete summary")
	}
	calls.BeginPass()
	if _, ok := calls.Resolve(a, 201, never); ok {
		t.Fatal("depth limit ignored")
	}
	calls.BeginPass()
	for i := range 51 {
		key := Call(a.Function, i, false, false, nil, nil)
		if _, ok := calls.Resolve(key, 0, func() Summary { return Summary{} }); !ok {
			t.Fatal("failed before widening")
		}
	}
	if !calls.Widened() || !calls.Wide(a.Function) {
		t.Fatal("expected widening")
	}
	calls.BeginPass()
	if calls.Widened() || !calls.Wide(a.Function) {
		t.Fatal("lost prior widening")
	}
}

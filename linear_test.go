package schedtest

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/native"

	"github.com/loov/schedtest/internal/search"
)

// TestLinearize checks that a sequential explanation respects both results and
// real-time ordering.
func TestLinearize(t *testing.T) {
	step := func(n int, op string) (int, int) {
		if op == "inc" {
			n++
		}
		return n, n
	}
	ops := []Operation[string, int]{{Start: 1, End: 4, Input: "inc", Output: 2}, {Start: 2, End: 3, Input: "inc", Output: 1}, {Start: 4, End: 5, Input: "get", Output: 2}}
	order, err := Linearize(0, ops, step)
	if err != nil || !slices.Equal(order, []int{1, 0, 2}) {
		t.Fatal(order, err)
	}
	ops[0].End = 2
	var violation Violation
	if _, err := Linearize(0, ops, step); !errors.As(err, &violation) {
		t.Fatal(err)
	}
}

// TestLinearPrefix checks how much of a previous explanation survives a change
// to the history.
func TestLinearPrefix(t *testing.T) {
	n := 0
	step := func(old, x int) (int, int) { n++; return x, old }
	p := linearPrefix[int, int, int]{calls: []Operation[int, int]{{1, 2, 1, 0}, {3, 4, 2, 1}, {5, 6, 3, 2}}}
	if err := p.check(0, 0, step); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	p.calls[2].Input = 4
	if err := p.check(2, 0, step); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	// Call 2 must linearize before call 1. Only call 0 can be reused.
	p.calls[1] = Operation[int, int]{3, 6, 2, 4}
	p.calls[2] = Operation[int, int]{4, 5, 4, 1}
	if err := p.check(1, 0, step); err != nil || len(p.states) != 1 {
		t.Fatal(p.states, err)
	}
	p.calls[2].Output = 0
	if err := p.check(2, 0, step); err == nil {
		t.Fatal("accepted impossible overlap")
	}
}

// BenchmarkLinearPrefix compares checking a whole history with rechecking its
// last call.
func BenchmarkLinearPrefix(b *testing.B) {
	p := linearPrefix[int, int, int]{}
	for i := range 64 {
		p.calls = append(p.calls, Operation[int, int]{2*i + 1, 2*i + 2, i + 1, i})
	}
	step := func(old, x int) (int, int) { return x, old }
	b.Run("full", func(b *testing.B) {
		for b.Loop() {
			if _, err := Linearize(0, p.calls, step); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("last", func(b *testing.B) {
		for b.Loop() {
			if err := p.check(63, 0, step); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// TestExplainHistory checks that an impossible result identifies the calls
// that led to it.
func TestExplainHistory(t *testing.T) {
	calls := []Operation[int, int]{{1, 2, 1, 0}, {3, 6, 2, 7}, {4, 5, 3, 8}, {7, 8, 4, 0}}
	_, err := Linearize(0, calls, func(old, next int) (int, int) { return next, old })
	if !errors.Is(err, Violation("history is not linearizable")) || !strings.Contains(err.Error(), "after calls [0]") || !strings.Contains(err.Error(), "call 1 (2) returned 7, expected 1") || !strings.Contains(err.Error(), "call 2 (3) returned 8, expected 1") || strings.Contains(err.Error(), "call 3 (") {
		t.Fatal(err)
	}
}

// TestLinearizeInput checks the 64 call limit and that invalid input is not
// reported as a Violation.
func TestLinearizeInput(t *testing.T) {
	step := func(old, x int) (int, int) { return x, old }
	var calls []Operation[int, int]
	for i := range 65 {
		calls = append(calls, Operation[int, int]{2*i + 1, 2*i + 2, i + 1, i})
	}
	if order, err := Linearize(0, calls[:64], step); err != nil || len(order) != 64 || order[63] != 63 {
		t.Fatal(order, err)
	}
	empty, err := Linearize(0, calls[:0], step)
	if err != nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
	for name, err := range map[string]error{
		"65 calls":       second(Linearize(0, calls, step)),
		"nil step":       second(Linearize[int, int, int](0, calls[:1], nil)),
		"empty interval": second(Linearize(0, []Operation[int, int]{{2, 2, 1, 0}}, step)),
	} {
		var v Violation
		if err == nil || errors.As(err, &v) {
			t.Errorf("%s: got %v, want an input error", name, err)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestLinearizeSignedZero(t *testing.T) {
	type state struct{ x any }
	ops := []Operation[int, bool]{{1, 3, 0, false}, {1, 3, 1, false}, {3, 4, 2, true}}
	order, err := Linearize(state{}, ops, func(s state, i int) (state, bool) {
		if i == 2 {
			return s, math.Signbit(imag(s.x.([1]complex128)[0]))
		}
		return state{[1]complex128{complex(0, math.Copysign(0, float64(i-1)))}}, false
	})
	if err != nil || !slices.Equal(order, []int{1, 0, 2}) {
		t.Fatal(order, err)
	}
}

func TestLinearizeDynamicOutput(t *testing.T) {
	var p linearPrefix[int, int, any]
	p.calls = []Operation[int, any]{{1, 2, 1, nil}}
	if err := p.check(0, 0, func(int, int) (int, any) { return 0, nil }); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []any{[]int{1}, struct{ X any }{map[int]int{}}} {
		p.calls[0].Output = bad
		if err := p.check(0, 0, func(int, int) (int, any) { return 0, bad }); err == nil {
			t.Fatal("accepted incomparable result")
		}
		_, err := Linearize(0, []Operation[int, any]{{0, 1, 1, nil}}, func(int, int) (int, any) { return 0, bad })
		if err == nil || !strings.Contains(err.Error(), "comparable") {
			t.Error(err)
		}
		_, err = Linearize(0, []Operation[int, any]{{0, 1, 1, bad}}, func(int, int) (int, any) { return 0, bad })
		if err == nil || !strings.Contains(err.Error(), "comparable") {
			t.Error(err)
		}
	}
}

func TestLinearizeDynamicState(t *testing.T) {
	for _, n := range []int{0, 1, 2} {
		for bad := -1; bad <= n; bad++ {
			state := func(i int) any {
				if i == bad {
					return [1]any{[]int{1}}
				}
				return nil
			}
			step := func(_ any, i int) (any, int) { return state(i), 0 }
			p := linearPrefix[any, int, int]{calls: []Operation[int, int]{{1, 2, 1, 0}, {3, 4, 2, 0}}[:n]}
			_, err := Linearize(state(0), p.calls, step)
			for _, e := range []error{err, p.check(0, state(0), step)} {
				if (e != nil) != (bad >= 0) || search.Has[Violation](e) {
					t.Errorf("%d operations, bad state %d: %v", n, bad, e)
				}
			}
		}
	}
}

// A static integer history needs space for the result, but no heap objects
// per call just to check that its values can be compared.
func TestLinearizeAllocations(t *testing.T) {
	var ops [64]Operation[int, int]
	for i := range ops {
		ops[i] = Operation[int, int]{2*i + 1, 2*i + 2, i + 1, i}
	}
	step := func(old, x int) (int, int) { return x, old }
	allocs := testing.AllocsPerRun(10, func() {
		if _, err := Linearize(0, ops[:], step); err != nil {
			t.Fatal(err)
		}
	})
	if allocs >= float64(len(ops)) {
		t.Fatalf("%.0f allocations for %d integer calls", allocs, len(ops))
	}
}

func TestLinearizeInvalidReference(t *testing.T) {
	for _, bad := range []any{[]int{1}, math.NaN(), [1]any{math.NaN()}} {
		for _, mismatch := range []int{0, 1} {
			step := func(any, int) (any, int) { return bad, mismatch }
			calls := []Operation[int, int]{{1, 2, 1, 0}}
			p := linearPrefix[any, int, int]{calls: calls}
			_, err := Linearize[any](nil, calls, step)
			_, initial := Linearize(bad, nil, step)
			for _, e := range []error{err, initial, p.check(0, nil, step)} {
				if !errors.Is(e, errReferenceState) {
					t.Errorf("reference %T, output %d: %v", bad, mismatch, e)
				}
			}
		}
	}
}

func TestHistoryMisuse(t *testing.T) {
	for _, bad := range []func(*History[int, int]){
		func(h *History[int, int]) { h.End(0, 0) },
		func(h *History[int, int]) { id := h.Begin(0); h.End(id, 1); h.End(id, 2) },
		func(h *History[int, int]) {
			for range 65 {
				h.Begin(0)
			}
		},
	} {
		_, err := native.Explore(t, func(s *Scenario) {
			var h History[int, int]
			s.Go("caller", func(*Actor) { bad(&h) })
		}, Options{})
		if f, ok := errors.AsType[*Failure](err); !ok || f.Matches(err) {
			t.Fatalf("want history misuse, got %v", err)
		}
	}
}

// TestLinearizeUnfinished checks that a call without an end is told apart
// from a call with an invalid interval.
func TestLinearizeUnfinished(t *testing.T) {
	step := func(s, in int) (int, int) { return s + in, s + in }
	for _, tt := range []struct {
		name    string
		history []Operation[int, int]
		want    string
	}{
		{"negative start", []Operation[int, int]{{Start: -1, Input: 7}}, "operation 0 (7) started but never ended"},
		{"only call", []Operation[int, int]{{Start: 1, Input: 7}}, "operation 0 (7) started but never ended"},
		{"second call", []Operation[int, int]{{1, 2, 1, 1}, {Start: 3, Input: 8}}, "operation 1 (8) started but never ended"},
		{"overlap", []Operation[int, int]{{Start: 1, Input: 9}, {2, 3, 1, 1}}, "operation 0 (9) started but never ended"},
		{"reversed", []Operation[int, int]{{Start: 4, End: 2}}, "invalid interval for operation 0"},
		{"empty", []Operation[int, int]{{Start: 2, End: 2}}, "invalid interval for operation 0"},
		{"never started", []Operation[int, int]{{}}, "invalid interval for operation 0"},
	} {
		if _, err := Linearize(0, tt.history, step); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
}

// Output matching uses Go equality even though reference states preserve
// the signs of zeros when they are used as search keys.
func TestLinearizeFloatOutputs(t *testing.T) {
	type result struct{ Value any }
	for _, tc := range []struct {
		got, want float64
		match     bool
	}{
		{0, math.Copysign(0, -1), true},
		{math.NaN(), math.NaN(), false},
	} {
		calls := []Operation[int, result]{{Start: 1, End: 2, Output: result{tc.got}}}
		step := func(int, int) (int, result) { return 0, result{tc.want} }
		_, err := Linearize(0, calls, step)
		if (err == nil) != tc.match {
			t.Errorf("matching %v with %v: %v", tc.got, tc.want, err)
		}
	}
}

package search

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
)

type pointerError struct{ id int }

var privatePointer = &pointerError{1}

func (e *pointerError) Error() string {
	if e == privatePointer {
		return "sentinel"
	}
	return "other"
}
func TestCyclicPanicValue(t *testing.T) {
	cycle := func() any {
		a := make([]any, 1)
		m := map[string]any{"slice": a}
		a[0] = m
		return a
	}
	m := tableMachine()
	m.Mutation.Apply = func(*tableState, Choice) { panic(cycle()) }
	m.Resume = func(tableState, Choice) tableState { panic(cycle()) }
	_, err := m.Explore(Options{Compact: true})
	if !Has[*Failure](err) || !Has[*PanicFailure](err) {
		t.Fatal(err)
	}
	shared := []int{1}
	if text := valueText([]any{shared, shared}); text != "[[1] [1]]" {
		t.Fatal(text)
	}
}

// A fresh key can have the same contents as a key shared by both runs.
// Which one the iterator visits first must not affect the comparison.
func TestPanicMapSharedKey(t *testing.T) {
	type key struct{ ref any }
	for _, wrap := range []func(*int) any{
		func(p *int) any { return p },
		func(p *int) any { return key{[1]*int{p}} },
	} {
		a, b, c := 1, 1, 1
		x := map[any]int{wrap(&a): 1, wrap(&b): 1}
		y := map[any]int{wrap(&a): 1, wrap(&c): 1}
		for range 200 {
			if match, err := ComparePanics(x, y); !match || err != nil {
				t.Fatalf("shared key %T: match %t, %v", wrap(&a), match, err)
			}
			x, y = y, x
		}
	}
}

// Even fresh keys can constrain one another. Only the first key
// points to itself, which identifies the key pointing to it in turn.
func TestPanicMapKeyChain(t *testing.T) {
	chain := func() map[*int]*int {
		a, b, c := 1, 1, 1
		return map[*int]*int{&a: &a, &b: &a, &c: &b}
	}
	x, y := chain(), chain()
	for range 200 {
		if match, err := ComparePanics(x, y); !match || err != nil {
			t.Fatalf("chain: match %t, %v", match, err)
		}
	}
}

// A missing scalar key decides the comparison even if the map is
// larger than the budget for matching independently allocated keys.
func TestPanicMapScalarKey(t *testing.T) {
	a, b := map[int]int{}, map[int]int{}
	for i := range 1<<16 + 1 {
		a[i], b[i+1] = 0, 0
	}
	if match, err := ComparePanics(a, b); match || err != nil {
		t.Fatalf("missing key: match %t, %v", match, err)
	}
}

// A sibling outside a map can also supply the decisive binding.
// Vary map order and also force the ambiguous field to come first.
func TestPanicMapSibling(t *testing.T) {
	graph := func() map[string]any {
		a, b := 1, 1
		return map[string]any{"keys": map[*int]int{&a: 1, &b: 1}, "first": &a}
	}
	x, y := graph(), graph()
	for range 200 {
		if match, err := ComparePanics(x, y); !match || err != nil {
			t.Fatalf("nested: match %t, %v", match, err)
		}
	}
	if match, err := ComparePanics([]any{x["keys"], x["first"]}, []any{y["keys"], y["first"]}); !match || err != nil {
		t.Fatalf("ordered: match %t, %v", match, err)
	}
}

// TestNaNKeyMismatch checks the map comparison directly. Native projection
// would compare the failure to its own full-copy replay first, which is
// inconclusive if both runs encounter a NaN key.
func TestNaNKeyMismatch(t *testing.T) {
	type key struct {
		n float64
		p *int
	}
	for _, pair := range [][2]any{
		{map[float64]int{math.NaN(): 1}, map[float64]int{1: 1}},
		{map[any]int{key{math.NaN(), nil}: 1, 2: 2}, map[any]int{key{}: 1, 2: 2}},
		{map[key]int{{math.NaN(), new(int)}: 1}, map[key]int{{0, new(int)}: 1}},
	} {
		for i, x := range pair {
			if match, err := ComparePanics(x, pair[1-i]); match || err != nil {
				t.Errorf("%T order %d: match %t, %v", x, i, match, err)
			}
		}
	}
}
func TestSharedPanicValue(t *testing.T) {
	var dag any = 0
	for range 17 {
		dag = []any{dag, dag}
	}
	if text := valueText(dag); len(text) > 100 {
		t.Errorf("expanded shared nodes to %d bytes", len(text))
	}
}
func TestLongPanicText(t *testing.T) {
	// A scalar message cannot expand by following shared references.
	prefix := strings.Repeat("x", 1<<16)
	if text := valueText([]string{prefix, prefix}); len(text) > 100 {
		t.Errorf("expanded repeated message to %d bytes", len(text))
	}
	for _, panicValue := range []func(string) any{
		func(s string) any { return s },
		func(s string) any { return Violation(s) },
		func(s string) any { return errors.New(s) },
	} {
		a, b := panicValue(prefix+"a"), panicValue(prefix+"b")
		if SamePanic(PanicError(a), PanicError(b)) {
			t.Errorf("different %T messages matched", a)
		}
		if valueText(a) != fmt.Sprint(a) {
			t.Errorf("lost %T message", a)
		}
	}
}

type unprintableInt int

func (u unprintableInt) Error() string { panic(u) }

// A formatting placeholder says nothing about the values outside the
// formatting budget, including the contents of a cycle.
func TestIncompletePanicMatch(t *testing.T) {
	prefix := strings.Repeat("x", 1<<16)
	cycle := func(x string) []any {
		v := []any{nil, x}
		v[0] = v
		return v
	}
	for _, values := range [][2]any{
		{[]string{prefix, prefix + "a"}, []string{prefix, prefix + "b"}},
		{cycle("a"), cycle("b")},
		{unprintableInt(1), unprintableInt(2)},
	} {
		a := &Failure{Cause: PanicError(values[0])}
		b := &Failure{Cause: PanicError(values[1])}
		if _, ok := a.Cause.(*PanicFailure).key(); ok {
			t.Errorf("incomplete %T has a replay key", values[0])
		}
		if a.Matches(b) || SamePanic(a.Cause, b.Cause) {
			t.Errorf("matched incomplete %T panic", values[0])
		}
	}
}

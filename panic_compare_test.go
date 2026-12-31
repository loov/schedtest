package schedtest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"
	"testing"
)

func specLeft() int  { return 0 }
func specRight() int { return 1 }

// Both runners must distinguish an inconclusive comparison from a
// definite mismatch. The native run and its model take opposite inputs.
func nativePanicPair(t *testing.T, a, b any, match, unknown bool) {
	t.Helper()
	cfg := ModelConfig{Replace: map[string]string{"schedtest.specLeft": Replacement(specRight)}}
	step := func(state, input int) (int, int) {
		if input == 0 {
			panic(a)
		}
		panic(b)
	}
	m, err := CompileLinear(cfg, 0, step, func(s *Scenario, h *History[int, int]) {
		s.Go("op", func(*Actor) { h.End(h.Begin(specLeft()), 0) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(Options{})
	r, err := m.ReplayNative(t, failure)
	if unknown {
		if !errors.Is(err, errPanicComparison) || r.Reproduced {
			t.Errorf("expected inconclusive replay, got match %t, %v", r.Reproduced, err)
		}
	} else if err != nil || r.Native == nil || r.Reproduced != match {
		t.Errorf("native replay match %t, want %t, error %v", r.Reproduced, match, err)
	}
}

type pointerError struct{ id int }

var privatePointer = &pointerError{1}

func (e *pointerError) Error() string {
	if e == privatePointer {
		return "sentinel"
	}
	return "other"
}

var errPrivate = errors.New("private")
var errPrivateWrapped = fmt.Errorf("private: %w", io.EOF)

func TestCompactPanicGraph(t *testing.T) {
	k, v := 42, 42
	neg := math.Copysign(0, -1)
	type key struct{ z complex128 }
	type view []int
	type first map[int]int
	type second map[int]int
	m1, m2, m3 := first{1: 1}, first{1: 1}, second{1: 1}
	s, u, v2 := []int{1, 1}, []int{1, 1}, []int{1, 1}
	other := []int{1, 2}
	a, b := [][2]int{{1, 2}}, [][2]int{{1, 2}}

	f := func() {}
	join := func(shared bool) error {
		e := errors.New("x")
		if shared {
			return errors.Join(e, e)
		}
		return errors.Join(e, errors.New("x"))
	}
	fresh := func(split bool) any {
		a, b := 1, 1
		value := &a
		if split {
			value = &b
		}
		return []any{&a, map[any]*int{[1]*int{&a}: value}}
	}
	multiple := func(b int) map[*int]int {
		a := 1
		return map[*int]int{&a: 1, &b: b}
	}
	shared := errors.Join(errPrivate, errPrivate)
	separate := errors.Join(errPrivate, io.EOF)
	for _, tc := range []struct {
		name           string
		a, b           any
		match, unknown bool
	}{
		{"capacity", make([]int, 1), make([]int, 1, 2), false, false},
		{"tail", []int{1, 2}[:1], []int{1, 3}[:1], false, false},
		{"second view tail", [][]int{s[:1:1], s[:1]}, [][]int{other[:1:1], other[:1]}, false, false},
		{"offset", [][]int{s, s[1:]}, [][]int{u, v2[1:]}, false, false},
		{"prefix", [][]int{s, s[:1]}, [][]int{u, v2[:1]}, false, false},
		{"named view", []any{s, view(s)}, []any{u, view(v2)}, false, false},
		{"element pointer", []any{s, &s[0]}, []any{u, &v2[0]}, false, false},
		{"empty view", []any{s[:0], &s[0]}, []any{u[:0], &v2[0]}, false, false},
		{"interior pointer", []any{a, &a[0][1]}, []any{a, &b[0][1]}, false, false},
		{"same views", []any{s, s[1:], view(s), &s[0]}, []any{u, u[1:], view(u), &u[0]}, true, false},
		{"map views", []any{m1, second(m1)}, []any{m2, m3}, false, false},
		{"shared map views", []any{m1, second(m1)}, []any{m2, second(m2)}, true, false},
		{"different map types", m1, second(m1), false, false},
		{"fresh key", map[*int]*int{&k: &k}, map[*int]*int{&v: &v}, true, false},
		{"fresh key fields", fresh(false), fresh(false), true, false},
		{"fresh key split", fresh(false), fresh(true), false, false},
		{"fresh keys", multiple(2), multiple(2), true, false},
		{"missing key", multiple(2), multiple(3), false, false},
		{"ambiguous keys", multiple(1), multiple(1), false, true},
		{"map key alias", map[*int]*int{&k: &k}, map[*int]*int{&k: &v}, false, false},
		{"map key nested", map[any]*int{[1]*int{&k}: &k}, map[any]*int{[1]*int{&k}: &v}, false, false},
		{"map key match", map[*int]*int{&k: &k}, map[*int]*int{&k: &k}, true, false},
		{"zero", neg, 0.0, false, false},
		{"complex", key{complex(0, neg)}, key{}, false, false},
		{"zero key", map[float64]int{neg: 0}, map[float64]int{0: 0}, false, false},
		{"complex key", map[any]int{key{complex(neg, 0)}: 0}, map[any]int{key{}: 0}, false, false},
		{"negative zeros", map[float64]int{neg: 0}, map[float64]int{neg: 0}, true, false},
		{"pointer sentinel", privatePointer, &pointerError{1}, false, true},
		{"pointer alias", []error{privatePointer}, []error{&pointerError{1}}, false, true},
		{"pointer match", privatePointer, privatePointer, true, false},
		{"pointer mismatch", privatePointer, &pointerError{2}, false, false},
		{"private sentinel", errPrivate, errors.New("private"), false, true},
		{"private match", errPrivate, errPrivate, true, false},
		{"wrapper identity", errPrivateWrapped, fmt.Errorf("private: %w", io.EOF), false, true},
		{"wrapper match", errPrivateWrapped, errPrivateWrapped, true, false},
		{"wrapper mismatch", errPrivateWrapped, fmt.Errorf("private: %w", io.ErrClosedPipe), false, false},
		{"multiple wraps", fmt.Errorf("%w %w", io.EOF, io.EOF), fmt.Errorf("%w %w", io.EOF, io.EOF), false, true},
		{"private wrapper", fmt.Errorf("read: %w", errPrivate), fmt.Errorf("read: %w", errors.New("private")), false, true},
		{"different leaf", errPrivate, errors.New("another"), false, false},
		{"directory", fs.SkipDir, errors.New(fs.SkipDir.Error()), false, false},
		{"walk", fs.SkipAll, errors.New(fs.SkipAll.Error()), false, false},
		{"sentinel", io.EOF, errors.New("EOF"), false, false},
		{"wrapped", fmt.Errorf("read: %w", io.EOF), fmt.Errorf("read: %w", errors.New("EOF")), false, false},
		{"sharing", join(true), join(false), false, false},
		{"unknown shared", join(true), join(true), false, true},
		{"unknown separate", join(false), join(false), false, true},
		{"shared", shared, shared, true, false},
		{"shared leaves", shared, errors.Join(errPrivate, errPrivate), false, true},
		{"separate", separate, separate, true, false},
		{"separate leaves", separate, errors.Join(errPrivate, io.EOF), false, true},
		{"slice", []func(){f}, []func(){f}, false, true},
		{"nan keys", map[float64]int{math.NaN(): 1}, map[float64]int{math.NaN(): 1}, false, true},
		{"nan", []float64{math.NaN()}, []float64{math.NaN()}, false, true},
		{"map", map[string]func(){"f": f}, map[string]func(){"f": f}, false, true},
		{"array", [1]any{f}, [1]any{f}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				a, b := tc.a, tc.b
				if reverse {
					a, b = b, a
				}
				nativePanicPair(t, a, b, tc.match, tc.unknown)
				m := tableMachine()
				m.Mutation.Apply = func(*tableState, Choice) { panic(a) }
				m.Resume = func(tableState, Choice) tableState { panic(b) }
				_, err := m.Explore(Options{Compact: true})
				switch {
				case tc.unknown:
					if !errors.Is(err, errPanicComparison) {
						t.Fatalf("expected inconclusive comparison, got %v", err)
					}
				case tc.match:
					if !has[*Failure](err) {
						t.Fatal(err)
					}
				default:
					planBug(t, err)
				}
			}
		})
	}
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
	if !has[*Failure](err) || !has[*panicFailure](err) {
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
			if match, err := comparePanics(x, y); !match || err != nil {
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
		if match, err := comparePanics(x, y); !match || err != nil {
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
	if match, err := comparePanics(a, b); match || err != nil {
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
		if match, err := comparePanics(x, y); !match || err != nil {
			t.Fatalf("nested: match %t, %v", match, err)
		}
	}
	if match, err := comparePanics([]any{x["keys"], x["first"]}, []any{y["keys"], y["first"]}); !match || err != nil {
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
			if match, err := comparePanics(x, pair[1-i]); match || err != nil {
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
		if samePanic(panicError(a), panicError(b)) {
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
		a := &Failure{Cause: panicError(values[0])}
		b := &Failure{Cause: panicError(values[1])}
		if _, ok := a.Cause.(*panicFailure).key(); ok {
			t.Errorf("incomplete %T has a replay key", values[0])
		}
		if a.Matches(b) || samePanic(a.Cause, b.Cause) {
			t.Errorf("matched incomplete %T panic", values[0])
		}
	}
}

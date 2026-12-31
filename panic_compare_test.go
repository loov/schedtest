package schedtest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"testing"

	"github.com/loov/schedtest/internal/search"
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
		if !errors.Is(err, search.ErrPanicComparison) || r.Reproduced {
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
					if !errors.Is(err, search.ErrPanicComparison) {
						t.Fatalf("expected inconclusive comparison, got %v", err)
					}
				case tc.match:
					if !search.Has[*Failure](err) {
						t.Fatal(err)
					}
				default:
					planBug(t, err)
				}
			}
		})
	}
}

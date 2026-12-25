package schedtest

import (
	"errors"
	"fmt"
	"io"
	"math"
	"testing"
)

func TestCompactPanicGraph(t *testing.T) {
	f := func() {}
	join := func(shared bool) error {
		e := errors.New("x")
		if shared {
			return errors.Join(e, e)
		}
		return errors.Join(e, errors.New("x"))
	}
	for _, tc := range []struct {
		name           string
		a, b           any
		match, unknown bool
	}{
		{"sentinel", io.EOF, errors.New("EOF"), false, false},
		{"wrapped", fmt.Errorf("read: %w", io.EOF), fmt.Errorf("read: %w", errors.New("EOF")), false, false},
		{"sharing", join(true), join(false), false, false},
		{"shared", join(true), join(true), true, false},
		{"separate", join(false), join(false), true, false},
		{"slice", []func(){f}, []func(){f}, false, true},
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

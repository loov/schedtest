package linear_test

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/linear"
)

// swap models an exchange by returning the new state and the previous value.
func swap(old, x int) (int, int) { return x, old }

// TestSwap checks concurrent atomic exchanges against the sequential swap
// model.
func TestSwap(t *testing.T) {
	spec := linear.Spec[int, int, int, int]{
		Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {
			var x atomic.Int32
			x.Store(int32(p.Config))
			linear.Run(s, h, p, func(v int) int { return int(x.Swap(int32(v))) })
		},
	}
	c := linear.Case[int, int]{Config: 3, Actors: linear.Repeat(2, 2, 1, 2)}
	stats := spec.Check(t, c, schedtest.Options{})
	if !stats.Complete || stats.Runs < 16 {
		t.Fatal(stats)
	}
}

// TestInputChoices finds and replays a failure on the last of 64 possible
// inputs.
func TestInputChoices(t *testing.T) {
	spec := linear.Spec[int, int, int, int]{Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {
			x := p.Config
			linear.Run(s, h, p, func(v int) int {
				old := x
				if v != 63 {
					x = v
				}
				return old
			})
		},
	}
	inputs := make([]int, 64)
	for i := range inputs {
		inputs[i] = i
	}
	c := linear.Case[int, int]{Actors: []linear.Script[int]{{inputs, {0}}}}
	m, err := spec.Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := m.Explore(schedtest.Options{})
	if err == nil || stats.Runs != 64 {
		t.Fatal(stats, err)
	}
	replay, e := m.ReplayNative(t, err)
	if e != nil || !replay.Reproduced {
		t.Fatal(replay, e)
	}
}

// TestInvalidCase rejects incomplete actor scripts before exploration.
func TestInvalidCase(t *testing.T) {
	spec := linear.Spec[int, int, int, int]{Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[int, int]) {},
	}
	for _, scripts := range [][]linear.Script[int]{nil, {nil}, {{{}}}, {make(linear.Script[int], 65)}} {
		if _, err := spec.Compile(linear.Case[int, int]{Actors: scripts}); err == nil {
			t.Fatal(scripts)
		}
	}
}

// TestMinimize shrinks a faulty exchange to the configuration and calls needed
// to reproduce it.
func TestMinimize(t *testing.T) {
	// state controls when the faulty exchange returns an incorrect previous value.
	type state struct{ Capacity, Value int }
	spec := linear.Spec[state, int, int, int]{Initial: func(s state) int { return s.Value }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *linear.Plan[state, int]) {
			x := p.Config.Value
			linear.Run(s, h, p, func(v int) int {
				old := x
				if v != 0 && p.Config.Capacity > 0 {
					return old + 1
				}
				x = v
				return old
			})
		}}
	c := linear.Case[state, int]{Config: state{5, 17}, Actors: linear.Repeat(3, 2, 7, 0)}
	got, err := spec.Minimize(c, schedtest.Options{}, linear.Shrink[state, int]{
		Config: func(s state) []state { return []state{{0, 0}, {1, 0}} },
		Input: func(x int) []int {
			if x > 1 {
				return []int{0, 1}
			}
			return nil
		},
	})
	want := linear.Case[state, int]{Config: state{1, 0}, Actors: linear.Repeat(1, 1, 1)}
	if err == nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	var buf strings.Builder
	if e := got.WriteRegression(&buf, "linear_test", "TestSwapFailure", "swapSpec", err.(*schedtest.Failure)); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(buf.String(), "state{Capacity: 1, Value: 0}") || !strings.Contains(buf.String(), "swapSpec.Check") ||
		!strings.Contains(buf.String(), `"github.com/loov/schedtest/linear"`) || !strings.Contains(buf.String(), "linear.Case[") {
		t.Fatal(buf.String())
	}
	if len(c.Actors) != 3 || c.Actors[0][0][0] != 7 {
		t.Fatal("mutated input")
	}
	m, e := spec.Compile(got)
	if e != nil {
		t.Fatal(e)
	}
	replay, e := m.ReplayNative(t, err)
	if e != nil || !replay.Reproduced {
		t.Fatal(e, replay)
	}
}

// TestRepeat checks that editing one generated call leaves the other scripts
// and source inputs intact.
func TestRepeat(t *testing.T) {
	inputs := []int{1, 2}
	actors := linear.Repeat(2, 2, inputs...)
	actors[0][0][0] = 42
	if inputs[0] != 1 || actors[0][1][0] != 1 || actors[1][0][0] != 1 {
		t.Fatal(actors)
	}
}

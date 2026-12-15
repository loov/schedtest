package object_test

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/object"
)

func swap(old, x int) (int, int) { return x, old }

func TestSwap(t *testing.T) {
	spec := object.Spec[int, int, int, int]{
		Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *object.Plan[int, int]) {
			var x atomic.Int32
			x.Store(int32(p.Config))
			object.Run(s, h, p, func(v int) int { return int(x.Swap(int32(v))) })
		},
	}
	c := object.Case[int, int]{Config: 3, Actors: object.Repeat(2, 2, 1, 2)}
	stats := spec.Check(t, c, schedtest.Options{})
	if !stats.Complete || stats.Runs < 16 {
		t.Fatal(stats)
	}
}

func TestInputChoices(t *testing.T) {
	spec := object.Spec[int, int, int, int]{Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *object.Plan[int, int]) {
			x := p.Config
			object.Run(s, h, p, func(v int) int {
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
	c := object.Case[int, int]{Actors: []object.Script[int]{{inputs, {0}}}}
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

func TestInvalidCase(t *testing.T) {
	spec := object.Spec[int, int, int, int]{Initial: func(n int) int { return n }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *object.Plan[int, int]) {},
	}
	for _, scripts := range [][]object.Script[int]{nil, {nil}, {{{}}}, {make(object.Script[int], 65)}} {
		if _, err := spec.Compile(object.Case[int, int]{Actors: scripts}); err == nil {
			t.Fatal(scripts)
		}
	}
}

func TestMinimize(t *testing.T) {
	type state struct{ Capacity, Value int }
	spec := object.Spec[state, int, int, int]{Initial: func(s state) int { return s.Value }, Step: swap,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, int], p *object.Plan[state, int]) {
			x := p.Config.Value
			object.Run(s, h, p, func(v int) int {
				old := x
				if v != 0 && p.Config.Capacity > 0 {
					return old + 1
				}
				x = v
				return old
			})
		}}
	c := object.Case[state, int]{Config: state{5, 17}, Actors: object.Repeat(3, 2, 7, 0)}
	got, err := spec.Minimize(c, schedtest.Options{}, object.Shrink[state, int]{
		Config: func(s state) []state { return []state{{0, 0}, {1, 0}} },
		Input: func(x int) []int {
			if x > 1 {
				return []int{0, 1}
			}
			return nil
		},
	})
	want := object.Case[state, int]{Config: state{1, 0}, Actors: object.Repeat(1, 1, 1)}
	if err == nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	var buf strings.Builder
	if e := got.WriteRegression(&buf, "object_test", "TestSwapFailure", "swapSpec", err.(*schedtest.Failure)); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(buf.String(), "state{Capacity: 1, Value: 0}") || !strings.Contains(buf.String(), "swapSpec.Check") {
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

func TestRepeat(t *testing.T) {
	inputs := []int{1, 2}
	actors := object.Repeat(2, 2, inputs...)
	actors[0][0][0] = 42
	if inputs[0] != 1 || actors[0][1][0] != 1 || actors[1][0][0] != 1 {
		t.Fatal(actors)
	}
}

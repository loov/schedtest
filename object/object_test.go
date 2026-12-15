package object_test

import (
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

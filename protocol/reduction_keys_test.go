package protocol

import (
	"math"
	"strings"
	"testing"
)

func TestReductionSignedZero(t *testing.T) {
	type state struct {
		step   int
		values [1]any
	}
	zero := state{3, [1]any{0.0}}
	neg := state{3, [1]any{math.Copysign(0, -1)}}
	for _, tc := range []struct {
		name        string
		left, right state
		extra       bool
		join        *state
		ok          bool
	}{
		{"same", neg, neg, false, &neg, true},
		{"different", zero, neg, false, nil, false},
		{"wrong join", zero, zero, false, &neg, false},
		{"ambiguous", zero, zero, true, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := Model[state]{Next: func(s state, n *Steps[state]) {
				switch s.step {
				case 0:
					n.Add("a", state{step: 1}, true)
					n.Add("b", state{step: 2}, true)
				case 1:
					n.Add("b", tc.left, true)
					if tc.extra {
						n.Add("b", neg, true)
					}
				case 2:
					n.Add("a", tc.right, true)
				}
			}}
			reduced := func(s state, n *Steps[state]) {
				if s.step == 0 {
					n.Add("a", state{step: 1}, true)
				} else {
					m.Next(s, n)
				}
			}
			var join func(state, state) (state, bool)
			if tc.join != nil {
				join = func(state, state) (state, bool) { return *tc.join, true }
			}
			if _, err := m.CheckReduction(state{}, reduced, join); (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
		})
	}
	m := Model[state]{Next: func(s state, n *Steps[state]) { n.Add("a", zero, true) }}
	if _, err := m.CheckReduction(state{}, func(s state, n *Steps[state]) { n.Add("a", neg, true) }, nil); err == nil {
		t.Fatal("changed prefix")
	}
}

func TestReductionInvalidState(t *testing.T) {
	for _, where := range []string{"initial", "prefix", "omitted", "successor", "join", "NaN"} {
		t.Run(where, func(t *testing.T) {
			at := func(pos string, value int) any {
				if where == pos {
					return []int{1}
				}
				if where == "NaN" && pos == "omitted" {
					return math.NaN()
				}
				return value
			}
			m := Model[any]{Next: func(s any, n *Steps[any]) {
				switch s {
				case 0:
					n.Add("a", at("prefix", 1), true)
					n.Add("b", at("omitted", 2), true)
				case 1:
					n.Add("b", at("successor", 3), true)
				case 2:
					n.Add("a", 3, true)
				}
			}}
			reduced := func(s any, n *Steps[any]) {
				if s == 0 {
					n.Add("a", at("prefix", 1), true)
				} else {
					m.Next(s, n)
				}
			}
			join := func(any, any) (any, bool) { return at("join", 3), true }
			if _, err := m.CheckReduction(at("initial", 0), reduced, join); err == nil || !strings.Contains(err.Error(), "comparable") {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestReductionDeclinedJoin(t *testing.T) {
	m := Model[any]{Next: func(s any, n *Steps[any]) {
		i := s.(int)
		if i&1 == 0 {
			n.Add("a", i|1, true)
		}
		if i&2 == 0 {
			n.Add("b", i|2, true)
		}
	}}
	reduced := func(s any, n *Steps[any]) { n.Add("a", s.(int)|1, true) }
	// A declined join supplies no expected state. Never compare its value.
	join := func(any, any) (any, bool) { return []int{1}, false }
	if _, err := m.CheckReduction(0, reduced, join); err == nil || !strings.Contains(err.Error(), "do not commute") {
		t.Fatalf("got %v", err)
	}
}

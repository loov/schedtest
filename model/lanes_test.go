package model_test

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

type worker int

func indexed(s *schedtest.Scenario) {
	slots := make([]int, 2)
	tmp := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			tmp[id] = 1
			slots[id] = tmp[id]
			a.Step("check")
			if slots[id] != 1 {
				panic("lost value")
			}
			slots[id]++
		})
	}
	model.Lanes(s, 0, worker(0), slots)
	model.Scratch(s, tmp)
}

func TestLanes(t *testing.T) {
	m, err := model.Compile(indexed)
	if err != nil {
		t.Fatal(err)
	}
	full := m.Search(t, schedtest.Options{})
	verified := m.Search(t, schedtest.Options{Verify: true, Symmetry: true})
	got := m.Search(t, schedtest.Options{Symmetry: true})
	if got != verified || got.States >= full.States {
		t.Fatal(full, verified, got)
	}
	// A caller can keep the state IDs it observes and replay from them.
	var states []model.State
	m.Check = func(s model.State) error { states = append(states, s); return nil }
	if m.Search(t, schedtest.Options{Symmetry: true}) != got || len(states) != got.Steps {
		t.Fatal(states)
	}
	for _, s := range states {
		m.Offer(s, 0)
	}
}

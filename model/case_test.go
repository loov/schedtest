package model_test

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

type counterCase struct {
	Limit int
	Next  [2]int
}

func (c *counterCase) Invariant() bool { return c.Next[0]+c.Next[1] <= c.Limit }

func addTwo(s *schedtest.Scenario, c *counterCase) {
	s.Group("writer", 2, func(a *schedtest.Actor) { c.Next[a.Index()]++ })
}

func TestCases(t *testing.T) {
	for _, n := range []int{2, 3} {
		input := counterCase{Limit: n}
		model.TestCase(t, &input, addTwo)
		if input.Next != [2]int{} {
			t.Fatal(input)
		}
	}
	m, err := model.CompileCase(&counterCase{Limit: 1}, addTwo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "invariant failed at case_test.go:16") {
		t.Fatal(err)
	}
	model.TestCase(t, 2, func(s *schedtest.Scenario, n int) {
		s.Group("worker", n, func(*schedtest.Actor) {})
	})
	model.Both(t, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) {}) })
}

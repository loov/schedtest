package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// counterCase gives two writers separate counters and a shared limit.
type counterCase struct {
	Limit int
	Next  [2]int
}

// Invariant bounds the sum of both writers' increments.
func (c *counterCase) Invariant() bool { return c.Next[0]+c.Next[1] <= c.Limit }

// addTwo increments each writer's own slot once.
func addTwo(s *schedtest.Scenario, c *counterCase) {
	s.Group("writer", 2, func(a *schedtest.Actor) { c.Next[a.Index()]++ })
}

// TestCases checks that copied cases leave the caller's input intact and
// report a failing invariant at its declaration.
func TestCases(t *testing.T) {
	for _, n := range []int{2, 3} {
		input := counterCase{Limit: n}
		schedtest.CheckCase(t, &input, addTwo, schedtest.Options{})
		if input.Next != [2]int{} {
			t.Fatal(input)
		}
	}
	m, err := schedtest.CompileCase(&counterCase{Limit: 1}, addTwo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "invariant failed at case_test.go:17") {
		t.Fatal(err)
	}
	schedtest.CheckCase(t, 2, func(s *schedtest.Scenario, n int) {
		s.Group("worker", n, func(*schedtest.Actor) {})
	}, schedtest.Options{})
	schedtest.Both(t, func(s *schedtest.Scenario) { s.Go("", func(*schedtest.Actor) {}) })
}

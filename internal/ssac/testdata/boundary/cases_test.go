package boundary_test

import (
	"strconv"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

type valueCase struct {
	delta int
	check struct {
		label   string
		enabled bool
	}
}

func variable(s *st.Scenario, n int) {
	s.Go("pick", func(a *st.Actor) {
		if a.Choose("pick", n) >= n {
			panic("invalid result")
		}
		n = 0
	})
}

func TestCases(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		makeMachine := func(n int) st.Machine[st.ModelState] {
			m, err := st.CompileCase(n, variable)
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		a, b := makeMachine(2), makeMachine(4)
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			for i, m := range []st.Machine[st.ModelState]{a, b, a} {
				got, err := m.Explore(opts)
				if err != nil || !got.Complete || got.Runs != []int{2, 4, 2}[i] {
					t.Fatal(got, err)
				}
			}
		}
		st.CheckCases(t, []int{1, 2, 3}, strconv.Itoa, variable, st.Options{})
		var tc valueCase
		tc.delta, tc.check.label, tc.check.enabled = 3, "pass", true
		got := st.CheckCase(t, tc, func(s *st.Scenario, tc valueCase) {
			s.Go("record", func(a *st.Actor) {
				if !tc.check.enabled || tc.check.label != "pass" {
					panic("wrong record")
				}
				a.Choose("n", tc.delta)
				tc.delta++
			})
			s.Invariant(func() bool { return tc.delta >= 3 && tc.delta <= 4 })
		}, st.Options{})
		if got.Runs != 3 || tc.delta != 3 {
			t.Fatal(got, tc)
		}
		got = st.CheckCase(t, [2]int{3, 5}, func(s *st.Scenario, p [2]int) {
			s.Go("array", func(a *st.Actor) { a.Choose("n", p[1]-p[0]) })
		}, st.Options{})
		if got.Runs != 2 {
			t.Fatal(got)
		}
	})
}

func TestCaseRejections(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		_, err := st.CompileCase([]int{1}, func(s *st.Scenario, xs []int) {
			s.Go("unsupported", func(*st.Actor) { xs[0]++ })
		})
		if err == nil || !strings.Contains(err.Error(), "cases_test.go:") {
			t.Fatal(err)
		}
		_, err = st.CompileCase(1, func(s *st.Scenario, n int) {
			s.Group("size", n, func(*st.Actor) {})
		})
		if err == nil || !strings.Contains(err.Error(), "cases_test.go:") {
			t.Fatal(err)
		}
		if _, err := st.CompileCaseWithConfig(st.ModelConfig{Interpret: true}, 2, variable); err == nil {
			t.Fatal("ignored config")
		}
		if _, err := st.CompileCase[int](1, nil); err == nil {
			t.Fatal("missing setup")
		}
	})
}

type alias = valueCase

func TestCaseCopies(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		compile := func(n int) {
			m, err := st.CompileCaseWithConfig(st.ModelConfig{}, alias{delta: n}, func(s *st.Scenario, x alias) {
				y := x
				x.delta = 7
				s.Go("copy", func(a *st.Actor) {
					if x.delta != 7 {
						panic("missed overwrite")
					}
					a.Choose("n", y.delta)
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Explore(st.Options{})
			if err != nil || got.Runs != n {
				t.Fatal(got, err)
			}
		}
		for _, n := range []int{2, 4, 3} {
			compile(n)
		}
		m, err := st.CompileCase([2]int{1, 2}, func(s *st.Scenario, input [2]int) {
			old := input[0]
			input[0] = 3
			s.Go("first", func(a *st.Actor) {
				if old != 1 || input[0] != 3 || input[1] != 2 {
					panic("wrong copy")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil {
			t.Fatal(err)
		}
	})
}

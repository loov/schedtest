package boundary_test

import (
	"errors"
	"reflect"
	"runtime"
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
	st.Run(t, func(t *testing.T) {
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
	st.Run(t, func(t *testing.T) {
		_, err := st.CompileCase([]int{1}, func(s *st.Scenario, xs []int) {
			s.Go("unsupported", func(*st.Actor) { xs[0]++ })
		})
		if err == nil || !strings.Contains(err.Error(), "cases_test.go:") {
			t.Fatal(err)
		}
		m, err := st.CompileCase(1, func(s *st.Scenario, n int) {
			s.Group("size", n, func(*st.Actor) {})
			s.Go("after", func(*st.Actor) {})
		})
		if err != nil || m.Actors != 2 {
			t.Fatal(m.Actors, err)
		}
		if got, err := m.Explore(st.Options{}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if _, err := st.CompileCaseWithConfig(st.ModelConfig{Mode: 255}, 2, variable); err == nil {
			t.Fatal("ignored config")
		}
		if _, err := st.CompileCase[int](1, nil); err == nil {
			t.Fatal("missing setup")
		}
	})
}

type alias = valueCase

func TestCaseCopies(t *testing.T) {
	st.Run(t, func(t *testing.T) {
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

func incCase(x *valueCase) { x.delta++ }

func pointer(s *st.Scenario, tc *valueCase) {
	alias := tc
	s.Go("change", func(a *st.Actor) {
		incCase(alias)
		a.Step("after")
		if tc.delta != 4 {
			panic("lost alias")
		}
		a.Choose("pick", tc.delta)
	})
	s.Invariant(func() bool { return tc.delta >= 3 && tc.delta <= 4 })
}

func TestCasePointer(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		input := &valueCase{delta: 3}
		m, err := st.CompileCase(input, pointer)
		if err != nil {
			t.Fatal(err)
		}
		input.delta = 9
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			stats, err := m.Explore(opts)
			if err != nil || stats.Runs != 4 || input.delta != 9 {
				t.Fatal(stats, err, input)
			}
		}
		n := 2
		got := st.CheckCase(t, &n, func(s *st.Scenario, p *int) {
			s.Go("inc", func(a *st.Actor) {
				*p++
				a.Choose("n", *p)
			})
		}, st.Options{})
		if got.Runs != 3 || n != 2 {
			t.Fatal(got, n)
		}
		arr := [2]int{1, 2}
		got = st.CheckCase(t, &arr, func(s *st.Scenario, p *[2]int) {
			s.Go("both", func(a *st.Actor) {
				p[0]++
				a.Choose("n", p[0]+p[1])
			})
		}, st.Options{})
		if got.Runs != 4 || arr[0] != 1 {
			t.Fatal(got, arr)
		}
	})
}

type guardedCase struct{ n int }

func (x *guardedCase) Invariant() bool { x.n++; return true }

func TestCasePointerErrors(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		_, err := st.CompileCase(nil, pointer)
		if err == nil || !strings.Contains(err.Error(), "nil case input") {
			t.Fatal(err)
		}
		m, err := st.CompileCase(new(valueCase), func(s *st.Scenario, x *valueCase) {
			s.Go("reassign", func(*st.Actor) { x = nil })
			s.Invariant(func() bool { return x == nil || x.delta == 0 })
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(st.Options{}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		m, err = st.CompileCase(new(guardedCase), func(s *st.Scenario, x *guardedCase) {
			s.Go("guard", func(*st.Actor) { x.n++ })
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(st.Options{}); err == nil || !strings.Contains(err.Error(), "invariant changed shared state") {
			t.Fatal(err)
		}
	})
}

// Same two writers as internal/modeltest.TestCases. Check the original
// method site even when an explicit check also fails on the last write.
type counterCase struct {
	Limit int
	Next  [2]int
}

func (c *counterCase) Invariant() bool { return c.Next[0]+c.Next[1] <= c.Limit }

func addTwo(s *st.Scenario, c *counterCase) {
	s.Group("writer", 2, func(a *st.Actor) { c.Next[a.Index()]++ })
	s.Invariant(func() bool { return c.Next[0]+c.Next[1] <= c.Limit })
}

func TestCaseInvariant(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		fn := runtime.FuncForPC(reflect.ValueOf((*counterCase).Invariant).Pointer())
		_, line := fn.FileLine(fn.Entry())
		want := st.Violation("cases_test.go:" + strconv.Itoa(line))
		for _, limit := range []int{2, 1, 3} {
			input := counterCase{Limit: limit}
			m, err := st.CompileCase(&input, addTwo)
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
				stats, err := m.Explore(opts)
				if limit < 2 {
					if got, ok := errors.AsType[st.Violation](err); !ok || got != want {
						t.Fatalf("want invariant at %s, got %v", want, err)
					}
				} else if err != nil || !stats.Complete {
					t.Fatal(err, stats)
				}
				if input.Next != [2]int{} {
					t.Fatal(input)
				}
			}
		}
	})
}

func TestCaseInitialCheck(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		// The input method and the explicit invariant both start false.
		m, err := st.CompileCase(&counterCase{Limit: -1}, addTwo)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Check(m.Initial); err != nil {
			t.Fatal("checked setup", err)
		}
		label, _ := m.Offer(m.Initial, 0)
		after := m.Resume(m.Initial, st.Choice{Label: label})
		if _, ok := errors.AsType[st.Violation](m.Check(after)); !ok {
			t.Fatal("missed first operation")
		}
		// A first operation that establishes the invariant must pass.
		m, err = st.Compile(initialize)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Check(m.Initial); err != nil {
			t.Fatal("checked setup", err)
		}
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			if stats, err := m.Explore(opts); err != nil || !stats.Complete {
				t.Fatal(stats, err)
			}
		}

		// The extra scheduling point before the shared write exposes
		// the false invariant after entry. Setup itself must still pass.
		shared, err := (st.ModelConfig{SharedMemory: true}).Compile(initialize)
		if err != nil {
			t.Fatal(err)
		}
		if err := shared.Check(shared.Initial); err != nil {
			t.Fatal("checked shared setup", err)
		}
		label, _ = shared.Offer(shared.Initial, 0)
		after = shared.Resume(shared.Initial, st.Choice{Label: label})
		if _, ok := errors.AsType[st.Violation](shared.Check(after)); !ok {
			t.Fatal("missed invariant before the shared write")
		}
	})
}

func initialize(s *st.Scenario) {
	var ready bool
	s.Go("init", func(*st.Actor) { ready = true })
	s.Invariant(func() bool { return ready })
}

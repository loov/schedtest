package caseinput

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func FromValue(s *schedtest.Scenario, in struct{ Picks [2]int }) {
	s.Go("choose", func(a *schedtest.Actor) {
		in.Picks[0]++
		a.Choose("pick", in.Picks[0]+in.Picks[1])
	})
}

func FromScalar(s *schedtest.Scenario, n int) {
	s.Go("choose", func(a *schedtest.Actor) { a.Choose("pick", n); n = 1 })
}

func FromPointer(s *schedtest.Scenario, n *int) {
	alias := n
	before := *n
	s.Go("choose", func(a *schedtest.Actor) {
		*alias++
		a.Choose("pick", *n+before)
	})
}

func TestCaseIsolation(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			p := 2
			m, err := (schedtest.ModelConfig{Mode: mode, SharedMemory: true}).CompileCase(&p, FromPointer)
			if err != nil {
				t.Fatal(err)
			}
			stats, err := m.Explore(schedtest.Options{Exhaustive: true})
			if err != nil || !stats.Complete || stats.Runs != 5 || p != 2 {
				t.Fatal(mode, p, stats, err)
			}
		}
		x := &input{Count: 2, Next: 3, Limit: 2}
		first, err := schedtest.CompileCase(x, Pick)
		if err != nil {
			t.Fatal(err)
		}
		x.Limit = 1
		second, err := schedtest.CompileCase(x, Pick)
		if err != nil {
			t.Fatal(err)
		}
		x.Count = 0
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
			for i, m := range []schedtest.Compiled{first, second, first} {
				stats, err := m.Explore(opts)
				if i == 1 {
					if _, ok := errors.AsType[schedtest.Violation](err); !ok {
						t.Fatal(err)
					}
				} else if err != nil || !stats.Complete {
					t.Fatal(stats, err)
				}
			}
			if x.Count != 0 || x.Got != 0 {
				t.Fatal(x)
			}
			for n := 1; n <= 3; n++ {
				p := n
				if got := schedtest.CheckCase(t, &p, FromPointer, opts); got.Runs != 2*n+1 || p != n {
					t.Fatal(got, p)
				}
				v := struct{ Picks [2]int }{[2]int{1, n}}
				if got := schedtest.CheckCase(t, v, FromValue, opts); got.Runs != n+2 {
					t.Fatal(got)
				}
				if got := schedtest.CheckCase(t, n, FromScalar, opts); got.Runs != n {
					t.Fatal(got)
				}
			}
		}
	})
}

func TestConditionalGroup(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, tc := range []struct {
			count, next, limit, runs int
		}{
			{2, 3, 4, 90},
			{2, 4, 3, 6},
			{3, 2, 1, 1},
		} {
			in := input{Count: tc.count, Next: tc.next, Limit: tc.limit}
			cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare}
			m, err := cfg.CompileCase(&in, Conditional)
			if err != nil {
				t.Fatal(err)
			}
			stats, err := m.Explore(schedtest.Options{Exhaustive: true})
			if err != nil || !stats.Complete || stats.Runs != tc.runs || in.Got != 0 {
				t.Fatal(in, stats, err)
			}
			in.Limit--
			m, err = cfg.CompileCase(&in, Conditional)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			if _, ok := errors.AsType[schedtest.Violation](err); !ok || in.Got != 0 {
				t.Fatal(in, err)
			}
		}
	})
}

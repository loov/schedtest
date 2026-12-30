package caseinput

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func FromValue(s *st.Scenario, in struct{ Picks [2]int }) {
	s.Go("choose", func(a *st.Actor) {
		in.Picks[0]++
		a.Choose("pick", in.Picks[0]+in.Picks[1])
	})
}

func FromScalar(s *st.Scenario, n int) {
	s.Go("choose", func(a *st.Actor) { a.Choose("pick", n); n = 1 })
}

func FromPointer(s *st.Scenario, n *int) {
	alias := n
	before := *n
	s.Go("choose", func(a *st.Actor) {
		*alias++
		a.Choose("pick", *n+before)
	})
}

func TestCaseIsolation(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
			p := 2
			m, err := st.CompileCaseWithConfig(st.ModelConfig{Mode: mode, SharedMemory: true}, &p, FromPointer)
			if err != nil {
				t.Fatal(err)
			}
			stats, err := m.Explore(st.Options{Exhaustive: true})
			if err != nil || !stats.Complete || stats.Runs != 5 || p != 2 {
				t.Fatal(mode, p, stats, err)
			}
		}
		x := &input{Count: 2, Next: 3, Limit: 2}
		first, err := st.CompileCase(x, Pick)
		if err != nil {
			t.Fatal(err)
		}
		x.Limit = 1
		second, err := st.CompileCase(x, Pick)
		if err != nil {
			t.Fatal(err)
		}
		x.Count = 0
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			for i, m := range []st.Machine[st.ModelState]{first, second, first} {
				stats, err := m.Explore(opts)
				if i == 1 {
					if _, ok := errors.AsType[st.Violation](err); !ok {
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
				if got := st.CheckCase(t, &p, FromPointer, opts); got.Runs != 2*n+1 || p != n {
					t.Fatal(got, p)
				}
				v := struct{ Picks [2]int }{[2]int{1, n}}
				if got := st.CheckCase(t, v, FromValue, opts); got.Runs != n+2 {
					t.Fatal(got)
				}
				if got := st.CheckCase(t, n, FromScalar, opts); got.Runs != n {
					t.Fatal(got)
				}
			}
		}
	})
}

func TestConditionalGroup(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		for _, tc := range []struct {
			count, next, limit, runs int
		}{
			{2, 3, 4, 90},
			{2, 4, 3, 6},
			{3, 2, 1, 1},
		} {
			in := input{Count: tc.count, Next: tc.next, Limit: tc.limit}
			cfg := st.ModelConfig{Mode: st.ModelCompare}
			m, err := st.CompileCaseWithConfig(cfg, &in, Conditional)
			if err != nil {
				t.Fatal(err)
			}
			stats, err := m.Explore(st.Options{Exhaustive: true})
			if err != nil || !stats.Complete || stats.Runs != tc.runs || in.Got != 0 {
				t.Fatal(in, stats, err)
			}
			in.Limit--
			m, err = st.CompileCaseWithConfig(cfg, &in, Conditional)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(st.Options{})
			if _, ok := errors.AsType[st.Violation](err); !ok || in.Got != 0 {
				t.Fatal(in, err)
			}
		}
	})
}

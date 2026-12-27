package boundary_test

import (
	"testing"

	st "github.com/loov/schedtest"
)

type result struct {
	n  int
	ok bool
}

func produce(a *st.Actor, v int) (int, result) {
	if a.Choose("available", 2) == 0 {
		return v, result{}
	}
	return v + 1, result{v, true}
}

func TestCaseRecord(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, input := range []int{-5, 0, 9} {
			m, err := st.CompileCase(input, func(s *st.Scenario, n int) {
				s.Go("read", func(a *st.Actor) {
					next, got := produce(a, n)
					a.Step("consume")
					if got.ok {
						if got.n != n || next != n+1 {
							panic("stale result")
						}
					} else if got.n != 0 || next != n {
						panic("expected empty")
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			stats, err := m.Explore(st.Options{Exhaustive: true})
			if err != nil || !stats.Complete || stats.Runs != 2 {
				t.Fatal(input, stats, err)
			}
		}
	})
}

package boundary_test

import (
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

type grid = [2][3]int

func TestCaseNestedArray(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, n := range []int{2, 4, 3} {
			value := grid{{2, 4, 6}, {1, 3, n}}
			m, err := st.CompileCase(value, func(s *st.Scenario, g grid) {
				old := g[1][2]
				g[1][2] = 9
				s.Go("pick", func(a *st.Actor) {
					g[0][2]++
					if g[0][2] != 7 || g[1][2] != 9 {
						panic("wrong row")
					}
					a.Choose("pick", old)
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
				stats, err := m.Explore(opts)
				if err != nil || stats.Runs != n {
					t.Fatal(n, stats, err)
				}
			}
		}
		cube := [2][2][2]int{}
		cube[1][0][1] = 3
		m, err := st.CompileCase(&cube, func(s *st.Scenario, p *[2][2][2]int) {
			s.Go("edit", func(a *st.Actor) {
				for i := range 2 {
					p[1][0][i]++
				}
				a.Choose("count", p[1][0][1])
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		cube[1][0][1] = 9
		stats, err := m.Explore(st.Options{Compact: true, Audit: true})
		if err != nil || stats.Runs != 4 || cube[1][0][1] != 9 {
			t.Fatal(cube, stats, err)
		}

		_, err = st.CompileCase(grid{}, func(s *st.Scenario, g grid) {
			s.Group("row", 2, func(a *st.Actor) { g[a.Index()][0]++ })
		})
		if err == nil || !strings.Contains(err.Error(), "array_test.go:") {
			t.Fatal(err)
		}
	})
}

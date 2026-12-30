package boundary_test

import (
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

type grid = [2][3]int

func TestCaseNestedArray(t *testing.T) {
	st.Run(t, func(t *testing.T) {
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
					p[1][a.Index()][i]++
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

		rows, err := st.CompileCase(grid{{1}, {2}}, func(s *st.Scenario, g grid) {
			s.Group("row", 2, func(a *st.Actor) {
				view := g[a.Index()][:]
				a.Step("write")
				for j := range 3 {
					g[a.Index()][j]++
				}
				if view[0] != a.Index()+2 || view[2] != 1 {
					panic("wrong row")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []st.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
			stats, err := rows.Explore(opts)
			if err != nil || !stats.Complete || opts.Exhaustive && stats.Runs != 6 {
				t.Fatal(stats, err)
			}
		}

		// Index includes preceding actors. Choose can reach both rows.
		access, err := st.CompileCase(grid{}, func(s *st.Scenario, g grid) {
			s.Go("first", func(*st.Actor) { g[0][0]++ })
			s.Go("index", func(a *st.Actor) { g[a.Index()][0]++ })
			s.Go("second", func(*st.Actor) { g[1][0]++ })
			s.Go("either", func(a *st.Actor) { g[a.Choose("row", 2)][0]++ })
		})
		if err != nil {
			t.Fatal(err)
		}
		first := access.Access(access.Initial, 0)
		index := access.Access(access.Initial, 1)
		second := access.Access(access.Initial, 2)
		pick := access.Resume(access.Initial, st.Choice{Actor: 3})
		either := access.Access(pick, 3)
		if first.Write == 0 || second.Write == 0 || first.Write&second.Write != 0 ||
			first.Read != first.Write || second.Read != second.Write ||
			index.Unknown || index.Write != second.Write || index.Read != second.Read ||
			either.Unknown || either.Write != first.Write|second.Write || either.Read != first.Read|second.Read {
			t.Fatal(first, index, second, either)
		}

		bad, err := st.CompileCase(grid{}, func(s *st.Scenario, g grid) {
			s.Group("row", 3, func(a *st.Actor) { g[a.Index()][0]++ })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = bad.Explore(st.Options{Compact: true, Audit: true})
		if err == nil || !strings.Contains(err.Error(), "array_test.go:") || !strings.Contains(err.Error(), "index out of range [2]") {
			t.Fatal(err)
		}
	})
}

func TestCaseGroupSearch(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		setup := func(s *st.Scenario) {
			slots := make([]int, 3)
			s.Group("write", 3, func(a *st.Actor) {
				i := a.Index()
				slots[i] = 1
				a.Step("consume")
				if slots[i] != 1 {
					panic("slot overwritten")
				}
			})
		}
		m, err := st.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		full := m.Search(t, st.Options{})
		if compact := m.Search(t, st.Options{Compact: true, Audit: true}); compact != full {
			t.Fatal(compact, full)
		}
		opts := st.Options{Reduction: st.ReductionDPOR, Verify: true}
		reduced := st.Check(t, setup, opts)
		if got := m.Search(t, opts); got != reduced || got.Steps != 6 || got.Runs != 1 {
			t.Fatal(got, reduced)
		}
		next := m.Resume(m.Initial, st.Choice{Actor: 0})
		m.Check = func(id st.ModelState) error {
			if id == next {
				return st.Violation("observer")
			}
			return nil
		}
		_, failure := m.Explore(st.Options{})
		if failure == nil || !strings.Contains(failure.Error(), "observer") {
			t.Fatal(failure)
		}
		if r, err := m.ReplayNative(t, failure); err == nil || r.Reference != nil || r.Native != nil {
			t.Fatal(r, err)
		}
	})
}

// A lane proof records a range too. Only an explicit Interchangeable
// call should replace the model's indexed search with the typed one.
func TestCaseLaneSearch(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		setup := func(s *st.Scenario) {
			type worker int
			slots := make([]int, 3)
			for i := range worker(3) {
				s.Go("worker", func(a *st.Actor) {
					slots[i] = 1
					a.Step("consume")
					if slots[i] != 1 {
						panic("lost")
					}
				})
			}
			st.Lanes(s, 0, slots)
		}
		m, err := st.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		full := m.Search(t, st.Options{})
		opts := st.Options{Symmetry: true, Verify: true}
		verified := m.Search(t, opts)
		if got := st.Check(t, setup, opts); got != verified {
			t.Fatal(got, verified)
		}
		if got := st.Check(t, setup, st.Options{}); got != full {
			t.Fatal(got, full)
		}
		reduced := m.Search(t, st.Options{Symmetry: true, Reduction: st.ReductionPartialOrder})
		// The first worker writes its slot before it stops. That one
		// speculative step rules out read-only entry, so the retry
		// visits the same states as the ordinary symmetry search.
		want := verified
		want.Steps++
		if verified.Steps >= full.Steps || reduced != want {
			t.Fatal(full, verified, reduced)
		}
	})
}

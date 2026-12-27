package caseinput

import st "github.com/loov/schedtest"

type grid struct {
	Cells [2][3]int
	Limit int
}

func (g *grid) Invariant() bool {
	return g.Cells[1][0] <= g.Limit && g.Cells[1][1] <= g.Limit && g.Cells[1][2] <= g.Limit
}

func addColumn[T ~int](p *[2][3]T, i int) {
	p[1][i] += p[0][i]
}

// The writer may change the source row before the copy or after it.
// A compact rollback has to restore the right element of the right row.
func Grid(s *st.Scenario, g *grid) {
	alias := g
	s.Go("copy", func(a *st.Actor) {
		i := a.Choose("column", 3)
		a.Step("add")
		addColumn(&alias.Cells, i)
	})
	s.Go("change", func(*st.Actor) { g.Cells[0][1]++ })
}

func DynamicRow(s *st.Scenario, p [2][3]int) {
	s.Group("change", 2, func(a *st.Actor) { p[a.Index()][1]++ })
}

func EmptyRow(s *st.Scenario, p [2][0]int) {
	s.Go("unused", func(*st.Actor) {})
}

func Oversize(s *st.Scenario, p [257][256]int) {
	s.Go("unused", func(*st.Actor) {})
}

func PointerRow(s *st.Scenario, p [2][3]*int) {
	s.Go("unused", func(*st.Actor) {})
}

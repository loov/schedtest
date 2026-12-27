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

func editRow[T ~int](a *st.Actor, cells *[2][3]T, i, j int) {
	row := &cells[i]
	p := &row[j]
	a.Step("edit")
	*p += 2
	row[j]++
}

// Both the row and its selected element survive the pause. The other
// actor can update the same element through a constant row address.
func DynamicRow(s *st.Scenario, g *grid) {
	s.Go("choose", func(a *st.Actor) {
		editRow(a, &g.Cells, a.Choose("row", 2), a.Choose("column", 3))
	})
	s.Go("increment", func(*st.Actor) { g.Cells[1][1]++ })
}

func OffsetGroup(s *st.Scenario, p [2][3]int) {
	s.Go("first", func(*st.Actor) {})
	s.Group("change", 2, func(a *st.Actor) { p[a.Index()][1]++ })
}

func TooManyChoices(s *st.Scenario, p [2][3]int) {
	s.Go("choose", func(a *st.Actor) { p[a.Choose("row", 3)][0]++ })
}

func UnknownRow(s *st.Scenario, p [2][3]int) {
	s.Go("choose", func(*st.Actor) { p[p[0][0]][0]++ })
}

func UnknownPlane(s *st.Scenario, p [2][3][4]int) {
	s.Group("choose", 2, func(a *st.Actor) { p[a.Index()][0][0]++ })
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

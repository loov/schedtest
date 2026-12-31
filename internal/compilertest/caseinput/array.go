package caseinput

import "github.com/loov/schedtest"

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
func Grid(s *schedtest.Scenario, g *grid) {
	alias := g
	s.Go("copy", func(a *schedtest.Actor) {
		i := a.Choose("column", 3)
		a.Step("add")
		addColumn(&alias.Cells, i)
	})
	s.Go("change", func(*schedtest.Actor) { g.Cells[0][1]++ })
}

func editRow[T ~int](a *schedtest.Actor, cells *[2][3]T, i, j int) {
	row := &cells[i]
	p := &row[j]
	a.Step("edit")
	*p += 2
	row[j]++
}

// Both the row and its selected element survive the pause. The other
// actor can update the same element through a constant row address.
func DynamicRow(s *schedtest.Scenario, g *grid) {
	s.Go("choose", func(a *schedtest.Actor) {
		editRow(a, &g.Cells, a.Choose("row", 2), a.Choose("column", 3))
	})
	s.Go("increment", func(*schedtest.Actor) { g.Cells[1][1]++ })
}

func OffsetGroup(s *schedtest.Scenario, p [2][3]int) {
	s.Go("first", func(*schedtest.Actor) {})
	s.Group("change", 2, func(a *schedtest.Actor) { p[a.Index()][1]++ })
}

func TooManyChoices(s *schedtest.Scenario, p [2][3]int) {
	s.Go("choose", func(a *schedtest.Actor) { p[a.Choose("row", 3)][0]++ })
}

func UnknownRow(s *schedtest.Scenario, p [2][3]int) {
	s.Go("choose", func(*schedtest.Actor) { p[p[0][0]][0]++ })
}

func UnknownPlane(s *schedtest.Scenario, p [2][3][4]int) {
	s.Group("choose", 2, func(a *schedtest.Actor) { p[a.Index()][0][0]++ })
}

func EmptyRow(s *schedtest.Scenario, p [2][0]int) {
	s.Go("unused", func(*schedtest.Actor) {})
}

func Oversize(s *schedtest.Scenario, p [257][256]int) {
	s.Go("unused", func(*schedtest.Actor) {})
}

func PointerRow(s *schedtest.Scenario, p [2][3]*int) {
	s.Go("unused", func(*schedtest.Actor) {})
}

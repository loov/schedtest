package rowcopy

import "github.com/loov/schedtest"

type table struct {
	cells [2][3]int
	saved [3]int
}

func swap[T ~int](a *schedtest.Actor, cells *[2][3]T, i int) {
	row := cells[i]
	a.Step("swap")
	cells[i][0]++
	cells[i] = cells[1-i]
	cells[1-i] = row
}

func Copy(s *schedtest.Scenario) {
	var t table
	t.cells[0][1] = 1
	t.cells[1][2] = 2
	s.Go("swap", func(a *schedtest.Actor) {
		swap(a, &t.cells, a.Choose("row", 2))
		t.saved[0]++
		t.saved = t.cells[0]
		if t.saved[0] != 0 || t.saved[1] != 0 || t.saved[2] != 2 || t.cells[1][1] != 1 {
			a.Fatal("wrong row")
		}
	})
}

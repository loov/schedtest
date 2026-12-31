package slices

import "github.com/loov/schedtest"

// Initial reads a pointer again after pausing. The two slices and the
// pointer all refer to the same array in the restored snapshot.
func Initial(s *schedtest.Scenario) {
	data := &[3]int{1, 2, 3}
	a := data[1:]
	b := a[:1]
	data[1] = -4
	b[0] = 5
	name := "start\n"
	ready := true
	high := uint64(1<<63 + 1)
	s.Go("write", func(actor *schedtest.Actor) {
		p := data
		actor.Step("update")
		p[1] = 7
		name = "done"
	})
	s.Go("check", func(actor *schedtest.Actor) {
		if !ready || high != 1<<63+1 || data[0] != 1 || data[2] != 3 || a[0] != b[0] {
			panic("setup")
		}
	})
	s.Invariant(func() bool { return (name == "start\n" && a[0] == 5) || (name == "done" && b[0] == 7) })
}

func ReassignArray(s *schedtest.Scenario) {
	p := &[2]int{1, 2}
	q := &[2]int{3, 4}
	s.Go("move", func(*schedtest.Actor) { p = q })
	s.Invariant(func() bool { return p[0] > 0 })
}

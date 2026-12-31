package slices

import "github.com/loov/schedtest"

// Pop takes an extra step only for a nonempty list. A stale pop can
// discard a concurrent push. It must still return the saved value.
func Pop(s *schedtest.Scenario) {
	var head *node
	var out int
	s.Group("push", 2, func(a *schedtest.Actor) {
		n := a.Choose("value", 2)
		head = &node{value: n + 1, next: head}
	})
	s.Go("pop", func(a *schedtest.Actor) {
		p := head
		v := 0
		if p != nil {
			a.Step("unlink")
			head = p.next
			v = p.value
		}
		a.Step("report")
		out = v
	})
	s.Invariant(func() bool { return head == nil || head.next != head })
	s.Invariant(func() bool { return out <= 2 })
}

// Branches writes the same field on either side of an optional
// suspension. Both gates that reach the join must claim that write.
func Branches(s *schedtest.Scenario) {
	var left, right, out int
	s.Group("choose", 2, func(a *schedtest.Actor) {
		n := a.Choose("path", 2)
		v := 10
		if n == 1 {
			left = 1
			a.Step("read")
			v = left + 10
		} else {
			right = 2
		}
		out = v
	})
	s.Invariant(func() bool { return right <= 2 && out <= 11 })
}

// Fork merges distinct published slices and a possibly nil pointer.
// Only the taken branch can supply a live register at the join.
func Fork(s *schedtest.Scenario) {
	view := make([]int, 1)
	var out int
	s.Go("owner", func(a *schedtest.Actor) {
		n := a.Choose("path", 3)
		var p *int
		var row []int
		if n == 0 {
			row = make([]int, 2)
			row[1] = 7
			p = &row[1]
			a.Step("keep")
		} else {
			row = make([]int, 1)
			row[0] = 4
			if n == 1 {
				p = &row[0]
			}
		}
		view = row
		a.Step("write")
		if p != nil {
			*p += 3
		}
		out = view[len(view)-1]
	})
	s.Invariant(func() bool { return out <= 10 })
}

func BackEdge(s *schedtest.Scenario) {
	s.Go("loop", func(a *schedtest.Actor) {
		for i := 0; i < 2; i++ {
			a.Step("repeat")
		}
	})
}

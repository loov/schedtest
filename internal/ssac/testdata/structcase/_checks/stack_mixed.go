package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	step := func(s worldSSA, id int) worldSSA {
		t.Helper()
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal(id, s)
		}
		next := m.Resume(s, st.Choice{Actor: id, Label: label})
		if err := m.Check(next); err != nil {
			t.Fatal(err, id, next)
		}
		return next
	}
	for first := range 2 {
		second := 1 - first
		leaf := step(m.Initial, first)
		both := step(leaf, second)
		for id, f := range both.Actors {
			// Publication changes only the outer caller's address.
			off := wordSSA(1)
			if id == first {
				off = 4
			}
			stack := both.Roots[id].Stack
			if f.Caller.Depth != 2 || f.data4 != [2]int{11, 13 + id} ||
				stack[0].R0 != (addrSSA{base: 2, off: off}) ||
				stack[1].R0 != (addrSSA{base: 4, off: 1}) {
				t.Fatal("wrong backing at leaf", id, both)
			}
		}
		// Restore the first leaf and publish after the private write.
		// The dead private bytes must disappear in either order.
		one := step(both, first)
		if one != step(step(leaf, first), second) ||
			one.Actors[first].Caller.Depth != 1 || one.Actors[first].data4 != [2]int{} {
			t.Fatal("wrong private lifetime", first, one)
		}
		// The second pop releases the last root of the older allocation.
		done := step(one, first)
		if done.Roots[first] != (rootsSSA{}) || done.W3 != 3 || done.W2 != [6]int{1, 7 + second} {
			t.Fatal("retained dead allocation", first, done)
		}
	}
}

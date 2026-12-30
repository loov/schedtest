package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestStackPrivateLayout(t *testing.T) {
	m := frame_StackPrivate_machineSSA()
	choose := m.Resume(m.Initial, st.Choice{Label: "caller"})
	if label, n := m.Offer(choose, 0); label != "depth" || n != 3 {
		t.Fatal(label, n)
	}
	// Revisit the empty stack between two paths with live data.
	for _, n := range []int{2, 0, 1, 2} {
		s := m.Resume(choose, st.Choice{Label: "depth", Variant: n})
		for written := 0; written <= n; written++ {
			f := s.Actors[0]
			depth := n - written
			var data [2]int
			if depth != 0 {
				data = [2]int{5, 7 + written}
			}
			if f.Caller.Depth != depth || f.data0 != data {
				t.Fatal("wrong private array", n, written, data, s)
			}
			for i, frame := range f.Caller.Stack {
				if (frame != (frame_StackPrivate_stackSSA{})) != (i < depth) {
					t.Fatal("wrong live frames", n, written, s)
				}
			}
			label, count := m.Offer(s, 0)
			if count != 1 {
				t.Fatal("missing pause", n, written, s)
			}
			s = m.Resume(s, st.Choice{Label: label})
		}
		if err := m.Check(s); err != nil || s.Actors[0] != (frame_StackPrivate_frameSSA{PC: -1}) {
			t.Fatal(n, err, s)
		}
	}
}

func TestStackMixedLayout(t *testing.T) {
	m := frame_StackMixed_machineSSA()
	step := func(s frame_StackMixed_worldSSA, id int) frame_StackMixed_worldSSA {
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
			off := frame_StackMixed_wordSSA(1)
			if id == first {
				off = 4
			}
			stack := both.Roots[id].Stack
			if f.Caller.Depth != 2 || f.data4 != [2]int{11, 13 + id} ||
				stack[0].R0 != (frame_StackMixed_addrSSA{base: 2, off: off}) ||
				stack[1].R0 != (frame_StackMixed_addrSSA{base: 4, off: 1}) {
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
		if done.Roots[first] != (frame_StackMixed_rootsSSA{}) || done.W3 != 3 || done.W2 != [6]int{1, 7 + second} {
			t.Fatal("retained dead allocation", first, done)
		}
	}
}

func TestStackFixedRootsLayout(t *testing.T) {
	m := frame_StackFixedRoots_machineSSA()
	s := m.Initial
	left, right := m.Access(s, 1), m.Access(s, 2)
	if left.Unknown || right.Unknown || left.Write&right.Write != 0 {
		t.Fatal("expected independent array writers", left, right)
	}
	for _, step := range []struct {
		label              string
		depth, left, right int
	}{
		{"caller", 0, 2, 0},
		{"push", 1, 2, 1},
		{"push", 2, 2, 1},
		{"leaf", 1, 2, 3},
		{"wrote", 0, 6, 3},
		{"wrote", 0, 6, 3},
	} {
		label, n := m.Offer(s, 0)
		if label != step.label || n != 1 {
			t.Fatal(step, label, n)
		}
		// Check the conflict made by this particular invocation even
		// when a shared PC also covers the other writer's array.
		a := m.Access(s, 0)
		if a.Unknown || s.W0[1] != step.left && a.Write&left.Write == 0 || s.W1[0] != step.right && a.Write&right.Write == 0 {
			t.Fatal("lost recursive store", step, a, left, right)
		}
		s = m.Resume(s, st.Choice{Label: label})
		if s.Actors[0].Caller.Depth != step.depth || s.W0 != [2]int{0, step.left} || s.W1 != [2]int{step.right, 0} {
			t.Fatal("wrong backing or offset", step, s)
		}
	}
}

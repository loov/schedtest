package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

type rootStack struct {
	data      [6]int
	depth, pc int
}

func TestStackRootsLayout(t *testing.T) {
	values := [3][2]int{{1, 7}, {1, 8}, {1, 10}}
	checkRootStack(t, frame_StackRoots_machineSSA(), values, func(s frame_StackRoots_worldSSA, id, depth, off int) rootStack {
		var want frame_StackRoots_rootsSSA
		if depth < 0 {
			if s.Roots[id] != want {
				t.Fatal("inactive writer retained a root", id, s)
			}
		} else {
			p := frame_StackRoots_addrSSA{base: 2, off: frame_StackRoots_wordSSA(off + 1)}
			for i := range depth {
				want.Stack[i].R0 = p
			}
			if s.Roots[id].Stack != want.Stack {
				t.Fatal("wrong stack addresses", id, want.Stack, s)
			}
		}
		f := s.Actors[id]
		return rootStack{s.W2, f.Caller.Depth, f.PC}
	})
}

func TestStackSwapRootsLayout(t *testing.T) {
	values := [3][2]int{{1, 7}, {2, 9}, {6, 11}}
	checkRootStack(t, frame_StackSwapRoots_machineSSA(), values, func(s frame_StackSwapRoots_worldSSA, id, depth, off int) rootStack {
		var want frame_StackSwapRoots_rootsSSA
		if depth < 0 {
			if s.Roots[id] != want {
				t.Fatal("inactive writer retained a root", id, s)
			}
		} else {
			p := frame_StackSwapRoots_addrSSA{base: 2, off: frame_StackSwapRoots_wordSSA(off + 1)}
			q := frame_StackSwapRoots_addrSSA{base: 2, off: frame_StackSwapRoots_wordSSA(off)}
			for i := range depth {
				want.Stack[i].R0, want.Stack[i].R1 = p, q
				p, q = q, p
			}
			if s.Roots[id].Stack != want.Stack {
				t.Fatal("wrong stack addresses", id, want.Stack, s)
			}
		}
		f := s.Actors[id]
		return rootStack{s.W2, f.Caller.Depth, f.PC}
	})
}

// Values record the leaf and both writes before adding the writer ID.
// A negative depth marks an inactive writer. Its entire root set must be empty.
func checkRootStack[S comparable](t *testing.T, m st.Machine[S], values [3][2]int, inspect func(S, int, int, int) rootStack) {
	// Identify arrays by writer, independent of the saved addresses.
	// The shared slice is copied first. Its predecessor follows it
	// while a suspended writer still owns that array.
	returnPC := -1
	paths := 0
	var walk func(S, [2]int, int)
	walk = func(s S, steps [2]int, published int) {
		var want [6]int
		var f rootStack
		for id, step := range steps {
			if step == 0 || step == 4 {
				f = inspect(s, id, -1, 0)
				if id != published {
					continue
				}
			}
			off := 0
			if id != published {
				off = 3 // Two elements and a one-past-the-end address.
			}
			v := values[min(step, 3)-1]
			want[off], want[off+1] = v[0], v[1]+id
			if step == 4 {
				continue
			}
			depth := 3 - step
			f = inspect(s, id, depth, off)
			if f.depth != depth {
				t.Fatal("wrong stack depth", id, steps, s)
			}
			if step >= 2 {
				if returnPC < 0 {
					returnPC = f.pc
				}
				if f.pc != returnPC {
					t.Fatal("expected one return PC", steps, s)
				}
			}
		}
		if f.data != want {
			t.Fatal("wrong write through saved pointer", steps, want, s)
		}
		if steps == [2]int{4, 4} {
			paths++
			return
		}
		for id, step := range steps {
			if step == 4 {
				continue
			}
			label, n := m.Offer(s, id)
			if n != 1 {
				t.Fatal("missing step", id, steps, s)
			}
			c := st.Choice{Actor: id, Label: label}
			next := m.Resume(s, c)
			after, owner := steps, published
			after[id]++
			if step == 0 {
				owner = id
			}
			walk(next, after, owner)
			if m.Resume(s, c) != next {
				t.Fatal("replay changed after exploring another order", steps, c)
			}
		}
	}
	walk(m.Initial, [2]int{}, -1)
	if paths != 70 {
		t.Fatal(paths)
	}
}

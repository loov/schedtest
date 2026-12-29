package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	// Array contents at the leaf and after the first and second writes,
	// before adding the writer ID to its second element.
	values := [3][2]int{{1, 7}, {1, 8}, {1, 10}}
	if swapSSA {
		values = [3][2]int{{1, 7}, {2, 9}, {6, 11}}
	}
	// Identify arrays by writer, independent of the saved addresses.
	// The shared slice is copied first. Its predecessor follows it
	// while a suspended writer still owns that array.
	returnPC := -1
	paths := 0
	var walk func(worldSSA, [2]int, int)
	walk = func(s worldSSA, steps [2]int, published int) {
		var want [6]int
		for id, step := range steps {
			if step == 0 || step == 4 {
				if s.Roots[id] != (rootsSSA{}) {
					t.Fatal("inactive writer retained a root", id, s)
				}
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
			f := s.Actors[id]
			depth := 3 - step
			if f.Caller.Depth != depth {
				t.Fatal("wrong stack depth", id, steps, s)
			}
			if step >= 2 {
				if returnPC < 0 {
					returnPC = f.PC
				}
				if f.PC != returnPC {
					t.Fatal("expected one return PC", steps, s)
				}
			}
			// Compare the entire stack, including cleared slots.
			var roots rootsSSA
			p := addrSSA{base: 2, off: wordSSA(off + 1)}
			q := addrSSA{base: 2, off: wordSSA(off)}
			for i := range depth {
				wantRootSSA(&roots, i, p, q)
				if swapSSA {
					p, q = q, p
				}
			}
			if s.Roots[id].Stack != roots.Stack {
				t.Fatal("wrong stack addresses", id, steps, roots.Stack, s)
			}
		}
		if s.W2 != want {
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

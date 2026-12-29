package structcase

import (
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	// The second return can reuse the first return's saved arguments.
	if size := unsafe.Sizeof(stackSSA{}); size > 2*unsafe.Sizeof(int(0)) {
		t.Fatal("expected at most two operands per level", size)
	}
	choose := m.Resume(m.Initial, st.Choice{Label: "caller"})
	if label, count := m.Offer(choose, 0); label != "depth" || count != 3 {
		t.Fatal(label, count)
	}
	var leaf, middle, join int
	var returns [2]int
	for n, want := range []int{1, 17, 297} {
		s := m.Resume(choose, st.Choice{Label: "depth", Variant: n})
		pause := func(path []int, label string, pc *int) {
			t.Helper()
			f := s.Actors[0]
			if *pc == 0 {
				*pc = f.PC
			}
			if f.PC != *pc || f.Caller.Depth != len(path) || len(f.Caller.Stack) != 2 {
				t.Fatal("wrong suspension", n, path, label, f)
			}
			for i, frame := range f.Caller.Stack {
				saved := int(f.Caller.Returns[i])
				if i >= len(path) {
					if saved != 0 || frame != (stackSSA{}) {
						t.Fatal("retained popped caller", path, i, frame)
					}
					continue
				}
				site := path[i]
				if returns[site] == 0 {
					returns[site] = saved
				}
				if saved == 0 || returns[site] != saved || returns[1-site] == saved {
					t.Fatal("wrong return destination", path, i, frame)
				}
			}
			if got, count := m.Offer(s, 0); got != label || count != 1 {
				t.Fatal(n, path, label, got, count)
			}
			// The last join (or the sole leaf at depth zero) returns
			// directly into the store that conflicts with the writer.
			if len(path) == 0 && pc != &middle {
				a, b := m.Access(s, 0), m.Access(s, 1)
				if a.Unknown || b.Unknown || a.Write&b.Write == 0 {
					t.Fatal("missing store on return", n, label, a, b)
				}
			}
			s = m.Resume(s, st.Choice{Label: label})
		}
		var walk func([]int)
		walk = func(path []int) {
			if len(path) == n {
				pause(path, "leaf", &leaf)
				return
			}
			walk(append(path, 0))
			pause(path, "middle", &middle)
			walk(append(path, 1))
			pause(path, "join", &join)
		}
		walk(nil)
		if s.W0 != want || s.Actors[0].Caller != (callerSSA{}) {
			t.Fatal("wrong result or retained stack", n, want, s)
		}
	}
}

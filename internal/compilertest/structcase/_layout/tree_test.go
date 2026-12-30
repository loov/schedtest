package structcase

import (
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
)

func TestTreesLayout(t *testing.T) {
	m := frame_Trees_machineSSA()
	s := m.Resume(m.Initial, st.Choice{Label: "tree"})
	leafPC := s.Actors[0].PC
	// The four leaves visit left/left, left/right, right/left and
	// right/right. The first call at either depth resumes at the same
	// place, distinct from the second call in the addition.
	var pc [2]int
	for leaf := range 4 {
		f := s.Actors[0]
		if f.PC != leafPC || f.Caller.Depth != 2 || len(f.Caller.Stack) != 2 {
			t.Fatal("expected one leaf PC and two stack entries", leaf, f)
		}
		for i, site := range [2]int{leaf / 2, leaf % 2} {
			saved := int(f.Caller.Returns[i])
			if pc[site] == 0 {
				pc[site] = saved
			}
			if saved == 0 || saved != pc[site] || saved == pc[1-site] {
				t.Fatal("wrong return destination", leaf, i, pc, f)
			}
		}
		if label, n := m.Offer(s, 0); label != "leaf" || n != 1 {
			t.Fatal(leaf, label, n)
		}
		s = m.Resume(s, st.Choice{Label: "leaf"})
	}
	if err := m.Check(s); err != nil || s.Actors[0] != (frame_Trees_frameSSA{PC: -1}) {
		t.Fatal("wrong tree sum or retained frame", err, s)
	}
}

func TestDeepTreeLayout(t *testing.T) {
	m := frame_DeepTree_machineSSA()
	s := m.Resume(m.Initial, st.Choice{Label: "caller"})
	first := s.Actors[0]
	if first.Caller.Depth != 0 || unsafe.Sizeof(first.Caller.Returns) != 6 {
		t.Fatal("wrong stack capacity or first depth", first)
	}
	s = m.Resume(s, st.Choice{Label: "leaf"})
	var pc [2]int
	for i := range 64 {
		f := s.Actors[0]
		if f.PC != first.PC || f.Caller.PC == first.Caller.PC || f.Caller.Depth != 6 {
			t.Fatal("wrong leaf or caller", i, f)
		}
		// In a depth-first traversal each bit selects the suspended
		// call at that level, from the root to the leaf.
		for j, saved := range f.Caller.Returns {
			bit := i >> (5 - j) & 1
			if pc[bit] == 0 {
				pc[bit] = int(saved)
			}
			if int(saved) != pc[bit] || int(saved) == pc[1-bit] {
				t.Fatal("wrong pending return", i, j, f)
			}
		}
		s = m.Resume(s, st.Choice{Label: "leaf"})
	}
	if err := m.Check(s); err != nil || s.Actors[0] != (frame_DeepTree_frameSSA{PC: -1}) {
		t.Fatal("wrong result or retained stack", s, err)
	}
}

func TestStackTreeChoiceLayout(t *testing.T) {
	m := frame_StackTreeChoice_machineSSA()
	// The second return can reuse the first return's saved arguments.
	if size := unsafe.Sizeof(frame_StackTreeChoice_stackSSA{}); size > 2*unsafe.Sizeof(int(0)) {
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
					if saved != 0 || frame != (frame_StackTreeChoice_stackSSA{}) {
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
		if s.W0 != want || s.Actors[0].Caller != (frame_StackTreeChoice_callerSSA{}) {
			t.Fatal("wrong result or retained stack", n, want, s)
		}
	}
}

func TestStackTreePrivateLayout(t *testing.T) {
	m := frame_StackTreePrivate_machineSSA()
	s := m.Resume(m.Initial, st.Choice{Label: "caller"})
	left := s.Actors[0]
	if left.data0 != [2]int{11, 0} || left.data1 != [2]int{0, 13} {
		t.Fatal("lost array before first return", s)
	}
	s = m.Resume(s, st.Choice{Label: "leaf"})
	right := s.Actors[0]
	if left.PC != right.PC || left.Caller.Returns[0] == right.Caller.Returns[0] {
		t.Fatal("wrong return destination", left, right)
	}
	if right.data0 != [2]int{} || right.data1 != [2]int{0, 13} {
		t.Fatal("inactive slot retained private backing zero", s)
	}
}

func TestStackTreeRootsLayout(t *testing.T) {
	m := frame_StackTreeRoots_machineSSA()
	if size := unsafe.Sizeof(frame_StackTreeRoots_stackRootsSSA{}); size > 2*unsafe.Sizeof(frame_StackTreeRoots_addrSSA{}) {
		t.Fatal("expected at most two saved addresses per level", size)
	}
	step := func(s frame_StackTreeRoots_worldSSA, id int) frame_StackTreeRoots_worldSSA {
		t.Helper()
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal("missing pause", id, s)
		}
		s = m.Resume(s, st.Choice{Actor: id, Label: label})
		if err := m.Check(s); err != nil {
			t.Fatal(id, err, s)
		}
		return s
	}
	for id := range m.Actors {
		s := step(m.Initial, id)
		pc := s.Actors[id].PC
		for i := range 4 {
			f := s.Actors[id]
			if f.PC != pc || f.Caller.Depth != 2 || len(f.Caller.Returns) != 2 {
				t.Fatal("wrong tree depth", i, f)
			}
			for depth, side := range [2]int{i / 2, i % 2} {
				if side == 1 && s.Roots[id].Stack[depth].R1 != (frame_StackTreeRoots_addrSSA{}) {
					t.Fatal("right call retained a dead address", i, depth, s)
				}
			}
			// Publish before and after each return. Collection must
			// update the same addresses in the two occupied levels.
			next := step(s, id)
			if step(next, 1-id) != step(step(s, 1-id), id) {
				t.Fatal("return changed after relocation", id, i, s)
			}
			s = next
		}
		if s.Roots[id].Stack != (frame_StackTreeRoots_rootsSSA{}).Stack || s.Actors[id].Caller != (frame_StackTreeRoots_callerSSA{}) {
			t.Fatal("retained caller after both returns", id, s)
		}
		step(step(s, 1-id), id)
	}
}

func TestSilentRootLayout(t *testing.T) {
	m := frame_SilentRoot_machineSSA()
	s := m.Resume(m.Initial, st.Choice{Label: "caller"})
	if label, count := m.Offer(s, 0); label != "branch" || count != 1 {
		t.Fatal("wrong pause", label, count)
	}
	branch, writer := m.Access(s, 0), m.Access(s, 1)
	if branch.Unknown || writer.Unknown || branch.Read&writer.Write == 0 || branch.Write&writer.Write == 0 {
		t.Fatal("lost access after silent return", branch, writer)
	}
	b := st.Choice{Label: "branch"}
	w := st.Choice{Actor: 1, Label: "writer"}
	after := m.Resume(m.Resume(s, b), w).W0
	before := m.Resume(m.Resume(s, w), b).W0
	if after != [2]int{0, 7} || before != [2]int{0, 10} {
		t.Fatal("wrong stores after silent return", after, before)
	}
}

func TestSilentTreeLayout(t *testing.T) {
	m := frame_SilentTree_machineSSA()
	s := m.Initial
	for _, step := range []string{"caller", "branch", "branch"} {
		if label, n := m.Offer(s, 0); label != step || n != 1 {
			t.Fatal("wrong step", label, n, s)
		}
		s = m.Resume(s, st.Choice{Label: step})
	}
	if label, n := m.Offer(s, 0); label != "branch" || n != 1 {
		t.Fatal("missing last branch", label, n, s)
	}
	a, b := m.Access(s, 0), m.Access(s, 1)
	if a.Unknown || b.Unknown || a.Write&b.Write == 0 {
		t.Fatal("silent child hid the conflicting return store", a, b)
	}
	caller := st.Choice{Label: "branch"}
	writer := st.Choice{Actor: 1, Label: "writer"}
	if m.Resume(m.Resume(s, writer), caller).W0 != 8 || m.Resume(m.Resume(s, caller), writer).W0 != -1 {
		t.Fatal("wrong stores on return")
	}
}

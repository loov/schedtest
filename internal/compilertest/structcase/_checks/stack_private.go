package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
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
				if (frame != (stackSSA{})) != (i < depth) {
					t.Fatal("wrong live frames", n, written, s)
				}
			}
			label, count := m.Offer(s, 0)
			if count != 1 {
				t.Fatal("missing pause", n, written, s)
			}
			s = m.Resume(s, st.Choice{Label: label})
		}
		if err := m.Check(s); err != nil || s.Actors[0] != (frameSSA{PC: -1}) {
			t.Fatal(n, err, s)
		}
	}
}

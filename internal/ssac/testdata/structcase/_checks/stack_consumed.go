package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for n, want := range []int{6, 7, 9} {
		s := m.Initial
		for i := 0; i < 7+n; i++ {
			label, count := m.Offer(s, 0)
			c := st.Choice{Label: label}
			if i == 5 {
				if label != "depth" || count != 3 {
					t.Fatal("wrong choice", label, count)
				}
				c.Variant = n
			} else if count != 1 {
				t.Fatal("missing pause", s)
			}
			s = m.Resume(s, c)
			f := s.Actors[0]
			for _, slot := range f.Caller.Stack[f.Caller.Depth:] {
				if slot != (stackSSA{}) {
					t.Fatal("retained depth", s)
				}
			}
		}
		if label, count := m.Offer(s, 0); label != "done" || count != 1 || s.W0 != want {
			t.Fatal("wrong sum", n, want, s)
		}
	}
}

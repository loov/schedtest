package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || !got.Complete || got.Runs != 2 {
		t.Fatal(got, err)
	}
	for i := range 2 {
		s := m.Resume(m.Initial, st.Choice{Label: "user"})
		s = m.Resume(s, st.Choice{Label: "element", Variant: i})
		s = m.Resume(s, st.Choice{Label: "update"})
		want := [3]int{5}
		want[1+i] = 5
		if s.W0 != want {
			t.Fatal(s.W0, want)
		}
	}
}

package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		if got, err := m.Explore(opts); err != nil || !got.Complete || got.Runs != 2 {
			t.Fatal(got, err)
		}
	}
	for _, v := range []int{1, 0, 1} {
		s := m.Initial
		for _, label := range []string{"owner", "length", "fill", "read"} {
			c := st.Choice{Label: label}
			if label == "length" {
				c.Variant = v
			}
			s = m.Resume(s, c)
		}
		// The model doubles the old capacity on growth.
		want := [8]int{4, 4, 9, 4, 6, 2, 4, 9}
		if v == 1 {
			want[2], want[3] = 0, 6
		}
		if s.W0 != want {
			t.Fatal(v, s.W0, want)
		}
	}
}

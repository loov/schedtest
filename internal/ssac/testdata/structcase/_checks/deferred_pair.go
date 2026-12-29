package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for bits := range 16 {
		s := m.Initial
		step := func(label string, count, variant int) {
			t.Helper()
			if got, n := m.Offer(s, 0); got != label || n != count {
				t.Fatal("wrong defer order", label, count, got, n)
			}
			s = m.Resume(s, st.Choice{Label: label, Variant: variant})
		}
		step("caller", 1, 0)
		var d [4]int
		for i := range d {
			d[i] = (bits >> i) & 1
			step("delta", 2, d[i])
			step("combine", 1, 0)
		}
		// Each combine doubles the swapped first result and adds
		// the adjusted second. Only the last delta touches the new pair.
		want := [4]int{
			34 + 5*d[0] + 3*d[1] + d[2],
			14 + 3*d[0] + d[1] + d[2],
			5 + d[3],
			1 + d[3],
		}
		if s.W0 != want {
			t.Fatal("wrong deferred results", d, s.W0, want)
		}
	}
}

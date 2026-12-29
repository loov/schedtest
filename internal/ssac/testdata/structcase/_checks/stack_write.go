package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	for _, label := range []string{"caller", "leaf", "add", "add"} {
		if got, n := m.Offer(s, 0); got != label || n != 1 {
			t.Fatal(label, got, n)
		}
		if label == "add" {
			// Returning from the root writes x within this step.
			// Both instances of the shared PC must cover that write.
			a := m.Access(s, 0)
			b := m.Access(s, 1)
			if a.Unknown || b.Unknown || a.Write&b.Write == 0 {
				t.Fatal("lost the conflicting return store", a, b)
			}
		}
		s = m.Resume(s, st.Choice{Label: label})
	}
}

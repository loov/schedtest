package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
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

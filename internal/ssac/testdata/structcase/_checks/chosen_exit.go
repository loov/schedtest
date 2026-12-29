package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	writer := m.Access(m.Initial, 1)
	if writer.Unknown || writer.Write == 0 {
		t.Fatal("missing competing writer", writer)
	}
	step := func(s worldSSA, label string, n, k int, writes uint64) worldSSA {
		t.Helper()
		if got, count := m.Offer(s, 0); got != label || count != n {
			t.Fatal("wrong pause", label, got, count)
		}
		if access := m.Access(s, 0); access.Unknown || access.Write != writes {
			t.Fatal("wrong return store", label, access, writes)
		}
		return m.Resume(s, st.Choice{Label: label, Variant: k})
	}
	s := step(m.Initial, "caller", 1, 0, 0)
	for _, want := range []int{30, 23, 15} {
		if got := step(s, "stop", 2, 1, writer.Write); got.W0 != want {
			t.Fatal("wrong early return", want, got)
		}
		s = step(s, "stop", 2, 0, writer.Write)
	}
	for i, label := range []string{"low", "high"} {
		leaf := step(s, "base", 2, i, 0)
		if got := step(leaf, label, 1, 0, writer.Write); got.W0 != 8+i {
			t.Fatal("wrong leaf result", label, got)
		}
	}
}

package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestSilentRootLayout(t *testing.T) {
	m := snapshot_SilentRoot_machineSSA()
	s := m.Resume(m.Initial, schedtest.Choice{Label: "caller"})
	if label, count := m.Offer(s, 0); label != "branch" || count != 1 {
		t.Fatal("wrong pause", label, count)
	}
	branch, writer := m.Access(s, 0), m.Access(s, 1)
	if branch.Unknown || writer.Unknown || branch.Read&writer.Write == 0 || branch.Write&writer.Write == 0 {
		t.Fatal("lost access after silent return", branch, writer)
	}
	b := schedtest.Choice{Label: "branch"}
	w := schedtest.Choice{Actor: 1, Label: "writer"}
	after := m.Resume(m.Resume(s, b), w).Shared.X0
	before := m.Resume(m.Resume(s, w), b).Shared.X0
	if after != [2]int{0, 7} || before != [2]int{0, 10} {
		t.Fatal("wrong stores after silent return", after, before)
	}
}

func TestSilentTreeLayout(t *testing.T) {
	m := snapshot_SilentTree_machineSSA()
	s := m.Initial
	for _, step := range []string{"caller", "branch", "branch"} {
		if label, n := m.Offer(s, 0); label != step || n != 1 {
			t.Fatal("wrong step", label, n, s)
		}
		s = m.Resume(s, schedtest.Choice{Label: step})
	}
	if label, n := m.Offer(s, 0); label != "branch" || n != 1 {
		t.Fatal("missing last branch", label, n, s)
	}
	a, b := m.Access(s, 0), m.Access(s, 1)
	if a.Unknown || b.Unknown || a.Write&b.Write == 0 {
		t.Fatal("silent child hid the conflicting return store", a, b)
	}
	caller := schedtest.Choice{Label: "branch"}
	writer := schedtest.Choice{Actor: 1, Label: "writer"}
	if m.Resume(m.Resume(s, writer), caller).Shared.X0 != 8 || m.Resume(m.Resume(s, caller), writer).Shared.X0 != -1 {
		t.Fatal("wrong stores on return")
	}
}

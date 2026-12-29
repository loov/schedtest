package modeltest

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	// Verify requires an acyclic state graph. The finite paired
	// fixture exercises all reductions with and without memory gates.
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		opts.MaxSteps = 200
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States > 20 {
			t.Fatal(opts, got, err)
		}
	}
}

func checkCompare(t *testing.T) {
	f := machineSSA()
	m, err := modelSSA(st.ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	mapped := map[st.ModelState]worldSSA{}
	reverse := map[worldSSA]st.ModelState{}
	var visit func(st.ModelState, worldSSA)
	visit = func(a st.ModelState, b worldSSA) {
		other, found := mapped[a]
		back, known := reverse[b]
		if found || known {
			if !found || !known || other != b || back != a {
				t.Fatal("state merge", a, b)
			}
			return
		}
		mapped[a], reverse[b] = b, a
		if len(mapped) > 21 || m.Check(a) != nil || f.Check != nil && f.Check(b) != nil {
			t.Fatal(a, b)
		}
		for id := range m.Actors {
			l, n := m.Offer(a, id)
			label, k := f.Offer(b, id)
			if n != k || n > 1 || n > 0 && !m.Unstarted(a, id) && l != label {
				t.Fatal(id, l, n, label, k)
			}
			if n > 0 {
				visit(m.Resume(a, st.Choice{Actor: id, Label: l}), f.Resume(b, st.Choice{Actor: id, Label: label}))
			}
		}
	}
	visit(m.Initial, f.Initial)
}

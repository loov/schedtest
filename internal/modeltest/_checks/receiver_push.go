package modeltest

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	got, err := m.Explore(st.Options{Compact: true, Audit: true})
	if err != nil || !got.Complete || got.States != 1 || got.Steps != 1 {
		t.Fatal(got, err)
	}
	label, n := m.Offer(m.Initial, 0)
	if n != 1 || m.Initial.Shared.X0 != 0 {
		t.Fatal(label, n, m.Initial)
	}
	s := m.Resume(m.Initial, st.Choice{Actor: 0, Label: label})
	if s.Shared.X0 != 1 || m.Initial.Shared.X0 != 0 || m.Access(m.Initial, 0).Write == 0 {
		t.Fatal("missing global update", s)
	}
	if _, n := m.Offer(s, 0); n != 0 {
		t.Fatal("actor still running")
	}
}

func checkCompare(t *testing.T) {
	m := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}, {Mode: st.ModelCompare}} {
		ref, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		options := []st.Options{{}}
		if cfg.Mode == st.ModelOptimized {
			options = append(options, st.Options{Reduction: st.ReductionDPOR, Verify: true})
		}
		for _, opts := range options {
			want, err := ref.Explore(opts)
			if err != nil || !want.Complete {
				t.Fatal(opts, want, err)
			}
			got, err := m.Explore(opts)
			if err != nil || got != want {
				t.Fatal(opts, got, want, err)
			}
		}
	}
}

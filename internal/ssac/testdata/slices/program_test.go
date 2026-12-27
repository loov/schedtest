package slices

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestGrow(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Interpret: true}, {Mode: st.ModelCompare}} {
		m, err := cfg.Compile(Grow)
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.Explore(st.Options{})
		if err != nil || !got.Complete || (cfg.Mode != st.ModelCompare && (got.States != 75 || got.Steps != 120 || got.Runs != 53)) {
			t.Fatal(got, err)
		}
		// Each writer takes four steps and chooses one of two capacities.
		all, err := m.Explore(st.Options{Exhaustive: true})
		if err != nil || !all.Complete || all.Runs != 70*2*2 {
			t.Fatal(all, err)
		}
	}
}

func TestCapture(t *testing.T) {
	m, err := st.Compile(Capture)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := m.Explore(st.Options{})
	if err != nil || !stats.Complete {
		t.Fatal(stats, err)
	}
	if stats.States != 74 || stats.Steps != 120 || stats.Runs != 53 {
		t.Fatal(stats)
	}
}

func TestShared(t *testing.T) {
	// SharedMemory adds a step for each shared access. Keep the
	// exhaustive comparison on the small graphs, including two writers
	// in Observe. Grow and Capture run Verify with explicit steps in
	// the generated machine tests.
	for _, tc := range []struct {
		setup  func(*st.Scenario)
		verify bool
	}{{Grow, false}, {Capture, false}, {Observe, true}, {Identity, true}, {Overlap, true}, {Direct, true}, {Offset, true}} {
		m, err := (st.ModelConfig{SharedMemory: true}).Compile(tc.setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, reduction := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
			got, err := m.Explore(st.Options{Reduction: reduction, Verify: tc.verify})
			if err != nil || !got.Complete {
				t.Fatal(reduction, got, err)
			}
		}
	}
}

func TestIdentity(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Interpret: true}} {
		m, err := cfg.Compile(Identity)
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.Explore(st.Options{})
		if err != nil || !got.Complete || got.States != 5 || got.Steps != 5 || got.Runs != 2 {
			t.Fatal(got, err)
		}
	}
}

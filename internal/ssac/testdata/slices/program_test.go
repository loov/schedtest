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
	// in Observe. Larger cases run Verify with explicit steps in
	// the generated machine tests.
	for _, tc := range []struct {
		setup  func(*st.Scenario)
		verify bool
	}{
		{Grow, false}, {Capture, false}, {Rebind, false}, {Reassign, true},
		{Publish, false}, {Replace, false}, {Chain, true}, {Boundary, true},
		{Observe, true}, {Identity, true}, {Overlap, true}, {Direct, true}, {Offset, true},
		{Links, false}, {Relay, false}, {Deep, true}, {Setup, true}, {Bulk, true},
		{Recursive, false}, {Diamond, true}, {Mutual, true},
		{Push, false}, {Drop, true},
	} {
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

func TestRebind(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Interpret: true}, {Mode: st.ModelCompare}} {
		m, err := cfg.Compile(Rebind)
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []st.Options{{}, {Exhaustive: true}} {
			got, err := m.Explore(opts)
			if err != nil || !got.Complete {
				t.Fatal(got, err)
			}
			if opts.Exhaustive || cfg.Mode == st.ModelCompare {
				if got.Runs != 80 || got.Steps != 224 {
					t.Fatal(got)
				}
			} else if got.Runs != 47 || got.Steps != 112 || got.States != 75 {
				t.Fatal(got)
			}
		}
	}
}

func TestPublish(t *testing.T) {
	for _, tc := range []struct {
		fn                         func(*st.Scenario)
		states, steps, runs, paths int
	}{{Reassign, 1, 1, 1, 1}, {Publish, 63, 84, 33, 80}, {Replace, 83, 132, 57, 280}} {
		for _, cfg := range []st.ModelConfig{{}, {Interpret: true}, {Mode: st.ModelCompare}} {
			m, err := cfg.Compile(tc.fn)
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Explore(st.Options{})
			if err != nil || !got.Complete {
				t.Fatal(got, err)
			}
			if cfg.Mode == st.ModelCompare {
				if got.Runs != tc.paths {
					t.Fatal(got)
				}
			} else if got.States != tc.states || got.Steps != tc.steps || got.Runs != tc.runs {
				t.Fatal(got)
			}
		}
	}
}

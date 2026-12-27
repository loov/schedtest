package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func TestGroups(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		fn                       func(*st.Scenario)
		states, steps, runs, all int
	}{
		{"Pop", Pop, 91, 170, 89, 408},
		{"Branches", Branches, 24, 40, 20, 46},
		{"Fork", Fork, 8, 8, 3, 3},
		{"Exchange", Exchange, 405, 728, 353, 2240},
		{"Roles", Roles, 235, 573, 344, 5040},
		{"Wide", Wide, 8, 12, 5, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
					if got.Runs != tc.all {
						t.Fatal(got)
					}
				} else if got.States != tc.states || got.Steps != tc.steps || got.Runs != tc.runs {
					t.Fatal(got)
				}
			}
		})
	}
}

func TestGroupsShared(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*st.Scenario)
		verify bool
	}{
		{"Pop", Pop, false},
		{"Branches", Branches, true},
		{"Fork", Fork, true},
		{"Wide", Wide, true},
		{"Exchange", Exchange, false},
		{"Roles", Roles, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				stats, err := m.Explore(st.Options{Reduction: r, Verify: tc.verify})
				if err != nil || !stats.Complete {
					t.Fatal(r, stats, err)
				}
			}
		})
	}
}

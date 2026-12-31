package slices

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestGroups(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		fn                       func(*schedtest.Scenario)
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
			for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
				m, err := cfg.Compile(tc.fn)
				if err != nil {
					t.Fatal(err)
				}
				got, err := m.Explore(schedtest.Options{})
				if err != nil || !got.Complete {
					t.Fatal(got, err)
				}
				if cfg.Mode == schedtest.ModelCompare {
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
		setup  func(*schedtest.Scenario)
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
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				stats, err := m.Explore(schedtest.Options{Reduction: r, Verify: tc.verify})
				if err != nil || !stats.Complete {
					t.Fatal(r, stats, err)
				}
			}
		})
	}
}

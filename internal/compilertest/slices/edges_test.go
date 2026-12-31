package slices

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestEdges(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		fn                       func(*schedtest.Scenario)
		states, steps, runs, all int
	}{{"Links", Links, 94, 148, 61, 280}, {"Relay", Relay, 89, 144, 61, 280}, {"Deep", Deep, 4, 4, 1, 1}, {"Setup", Setup, 2, 2, 1, 1}, {"Bulk", Bulk, 4, 4, 1, 1}} {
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

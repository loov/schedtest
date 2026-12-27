package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func TestEdges(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		fn                       func(*st.Scenario)
		states, steps, runs, all int
	}{{"Links", Links, 94, 148, 61, 280}, {"Relay", Relay, 89, 144, 61, 280}, {"Deep", Deep, 4, 4, 1, 1}, {"Setup", Setup, 2, 2, 1, 1}, {"Bulk", Bulk, 4, 4, 1, 1}} {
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

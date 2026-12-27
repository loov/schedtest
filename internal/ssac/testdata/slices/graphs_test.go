package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func TestGraphs(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		fn                       func(*st.Scenario)
		states, steps, runs, all int
	}{
		{"Push", Push, 151, 200, 73, 280},
		{"Drop", Drop, 3, 3, 1, 1},
		{"Recursive", Recursive, 94, 148, 61, 280},
		{"Diamond", Diamond, 4, 4, 1, 1},
		{"Mutual", Mutual, 15, 24, 10, 20},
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

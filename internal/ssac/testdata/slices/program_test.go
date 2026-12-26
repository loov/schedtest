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

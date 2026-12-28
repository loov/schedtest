package maps

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestSharedMaps(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
			m, err := (st.ModelConfig{Mode: mode, SharedMemory: true}).Compile(Merge)
			if err != nil {
				t.Fatal(mode, err)
			}
			got, err := m.Explore(st.Options{})
			runs, steps, states := 29, 57, 30
			if mode != st.ModelOptimized {
				runs, steps, states = 90, 360, 360
			}
			if err != nil || !got.Complete || got.Runs != runs || got.Steps != steps || got.States != states {
				t.Fatal(mode, got, err)
			}
		}
	})
}

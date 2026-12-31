package maps

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestSharedMaps(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			m, err := (schedtest.ModelConfig{Mode: mode, SharedMemory: true}).Compile(Merge)
			if err != nil {
				t.Fatal(mode, err)
			}
			got, err := m.Explore(schedtest.Options{})
			runs, steps, states := 29, 57, 30
			if mode != schedtest.ModelOptimized {
				runs, steps, states = 90, 360, 360
			}
			if err != nil || !got.Complete || got.Runs != runs || got.Steps != steps || got.States != states {
				t.Fatal(mode, got, err)
			}
		}
	})
}

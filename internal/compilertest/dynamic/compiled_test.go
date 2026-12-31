package dynamic

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCompiledExercise(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			m, err := (schedtest.ModelConfig{Mode: mode}).Compile(exercise)
			if err != nil {
				t.Fatal(mode, err)
			}
			got, err := m.Explore(schedtest.Options{})
			if err != nil || !got.Complete || got.Runs != 2 || got.Steps != 7 || got.States != 7 {
				t.Fatal(mode, got, err)
			}
		}
	})
}

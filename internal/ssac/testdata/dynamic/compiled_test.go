package dynamic

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestCompiledExercise(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
			m, err := (st.ModelConfig{Mode: mode}).Compile(exercise)
			if err != nil {
				t.Fatal(mode, err)
			}
			got, err := m.Explore(st.Options{})
			if err != nil || !got.Complete || got.Runs != 2 || got.Steps != 7 || got.States != 7 {
				t.Fatal(mode, got, err)
			}
		}
	})
}

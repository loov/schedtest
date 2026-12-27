package lanes

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestLaneShared(t *testing.T) {
	t.Run("Two", func(t *testing.T) { checkShared(t, Two) })
	t.Run("Callback", func(t *testing.T) { checkShared(t, Callback) })
	t.Run("Receive", func(t *testing.T) { checkShared(t, Receive) })
	t.Run("InferredFields", func(t *testing.T) { checkShared(t, InferredFields) })
	t.Run("PrivateLock", func(t *testing.T) { checkShared(t, PrivateLock) })
}

func checkShared(t *testing.T, setup func(*st.Scenario)) {
	m, err := (st.ModelConfig{SharedMemory: true}).Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
		got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
		if err != nil || !got.Complete {
			t.Fatal(r, got, err)
		}
	}
	got, err := m.Explore(st.Options{Symmetry: true, Verify: true})
	if err != nil || !got.Complete || got.SymmetryDropped != "" {
		t.Fatal(got, err)
	}
}

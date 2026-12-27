package lanes

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestLaneShared(t *testing.T) {
	m, err := (st.ModelConfig{SharedMemory: true}).Compile(Two)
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

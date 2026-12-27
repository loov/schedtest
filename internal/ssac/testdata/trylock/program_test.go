package trylock

import (
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/ssac/testdata/mutex"
	"github.com/loov/schedtest/internal/ssac/testdata/rwmutex"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*st.Scenario)
	}{
		{"Try", mutex.Try},
		{"TryRead", rwmutex.TryRead},
		{"TryWrite", rwmutex.TryWrite},
		{"Plain", Plain},
		{"Read", Read},
		{"Windows", Windows},
		{"FailedWrite", FailedWrite},
		{"Join", Join},
		{"Observe", Observe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}

package trylock

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compilertest/mutex"
	"github.com/loov/schedtest/internal/compilertest/rwmutex"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*schedtest.Scenario)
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
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}

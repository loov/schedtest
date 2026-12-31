package atomics

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){Compete, Words, Argument, Repeated, Deferred, ConditionalDefer, ConditionalStores} {
		m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			if stats, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone}); err != nil || !stats.Complete {
				t.Fatal(r, stats, err)
			}
		}
	}
}

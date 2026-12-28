package atomics

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, setup := range []func(*st.Scenario){Compete, Words, Argument, Repeated, Deferred, ConditionalDefer, ConditionalStores} {
		m, err := (st.ModelConfig{SharedMemory: true}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
			if stats, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone}); err != nil || !stats.Complete {
				t.Fatal(r, stats, err)
			}
		}
	}
}

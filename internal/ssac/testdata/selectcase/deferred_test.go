package selectcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestDeferredCloseShared(t *testing.T) {
	for _, setup := range []func(*st.Scenario){DeferredOnly, DeferredHelper} {
		m, err := (st.ModelConfig{SharedMemory: true}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
			if got, err := m.Explore(st.Options{Reduction: r, Verify: true}); err != nil || !got.Complete {
				t.Fatal(r, got, err)
			}
		}
	}
}

func TestCaseDeferredClose(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(DeferredHelper)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(st.Options{Compact: true, Audit: true, Verify: true}); err != nil || !got.Complete || got.Runs != 7 {
			t.Fatal(got, err)
		}
	})
}

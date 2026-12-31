package selectcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestDeferredCloseShared(t *testing.T) {
	checkCloseShared(t, DeferredOnly)
	checkCloseShared(t, DeferredHelper)
}

func TestAtomicCloseShared(t *testing.T) {
	checkCloseShared(t, AtomicClose)
}

func checkCloseShared(t *testing.T, setup func(*schedtest.Scenario)) {
	t.Helper()
	m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
		if got, err := m.Explore(schedtest.Options{Reduction: r, Verify: true}); err != nil || !got.Complete {
			t.Fatal(r, got, err)
		}
	}
}

func TestCaseDeferredClose(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(DeferredHelper)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{Compact: true, Audit: true, Verify: true}); err != nil || !got.Complete || got.Runs != 7 {
			t.Fatal(got, err)
		}
	})
}

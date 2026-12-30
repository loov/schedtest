package caseinput

import (
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func TestQueueHistory(t *testing.T) {
	for capacity := range 3 {
		m, err := snapshot_QueueHistory_machineSSA(capacity)
		if err != nil || m.History == nil {
			t.Fatal(capacity, err)
		}
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			if got, err := m.Explore(opts); err != nil || !got.Complete {
				t.Fatal(opts, got, err)
			}
		}
	}
}

// Inspect every prefix, including offers that remain parked and
// handoffs that the other actor has not consumed yet.
func TestQueueHistoryPrefixes(t *testing.T) {
	for capacity := range 3 {
		f, err := snapshot_QueueHistory_machineSSA(capacity)
		if err != nil {
			t.Fatal(err)
		}
		m, err := st.ManagedCaseFixture(st.ModelConfig{}, capacity, QueueHistory)
		if err != nil {
			t.Fatal(err)
		}
		var walk func(snapshot_QueueHistory_worldSSA, []st.Event)
		walk = func(s snapshot_QueueHistory_worldSSA, path []st.Event) {
			a, b := slices.Clone(path), slices.Clone(path)
			got, want := f.History(a), m.History(b)
			compare := func() {
				t.Helper()
				for i := range path {
					if a[i].Causes == nil || !slices.Equal(a[i].Causes, b[i].Causes) || !slices.Equal(a[i].Sync, b[i].Sync) {
						t.Fatal(capacity, path, i, a[i], b[i])
					}
				}
			}
			compare()
			// Compare after each replay. Replaying both at once could
			// hide duplicate wake records in their shared history code.
			f.History(a)
			compare()
			m.History(b)
			compare()
			// The model's channel resource name includes a heap address.
			for i := range want {
				want[i].Resource = "channel"
			}
			if !slices.Equal(got, want) {
				t.Fatal(capacity, path, got, want)
			}
			for id := range f.Actors {
				label, n := f.Offer(s, id)
				for v := range n {
					c := st.Choice{Actor: id, Label: label, Variant: v}
					walk(f.Resume(s, c), append(path, st.Event{Step: len(path) + 1, Choice: c}))
				}
			}
		}
		walk(f.Initial, nil)
	}
}

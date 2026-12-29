package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestRecoverBool(t *testing.T) {
	t.Run("inline", func(t *testing.T) { checkRecoverBool(t, fixed_RecoverBool_machineSSA) })
	t.Run("frame", func(t *testing.T) { checkRecoverBool(t, frame_RecoverBool_machineSSA) })
}

// Only index two returns normally. Zero panics explicitly, one
// divides by zero and three indexes past the end of the slice.
func resultLabel(call string, i int) string {
	if i == 2 {
		return call + " normal"
	}
	return call + " recovered"
}

func checkResults[S comparable](t *testing.T, m st.Machine[S]) {
	t.Helper()
	for first := range 4 {
		for second := range 4 {
			path := []st.Choice{
				{Label: "caller"},
				{Label: "first", Variant: first},
				{Label: "last"},
				{Label: "second", Variant: second},
				{Label: "last"},
				{Label: "returned"},
				{Label: resultLabel("first", first)},
				{Label: resultLabel("second", second)},
			}
			s := m.Initial
			for i, c := range path {
				label, count := m.Offer(s, 0)
				if label != c.Label || count != [...]int{1, 4, 1, 4, 1, 1, 1, 1}[i] {
					t.Fatal(path, i, label, count)
				}
				s = m.Resume(s, c)
				if m.Check != nil {
					if err := m.Check(s); err != nil {
						t.Fatal(path, i, err)
					}
				}
			}
			if _, count := m.Offer(s, 0); count != 0 {
				t.Fatal("unexpected step after both results", path)
			}
			if _, err := m.Explore(st.Options{Schedule: st.Schedule(path)}); err != nil {
				t.Fatal(path, err)
			}
		}
	}
}

func checkSearch[S comparable](t *testing.T, m st.Machine[S]) {
	t.Helper()
	for _, opts := range []st.Options{
		{}, {Exhaustive: true},
		{Reduction: st.ReductionEntry, Verify: true},
		{Reduction: st.ReductionPartialOrder, Verify: true},
		{Reduction: st.ReductionDynamicOrder, Verify: true},
		{Reduction: st.ReductionDPOR, Verify: true},
	} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 16 {
			t.Fatal(opts, got, err)
		}
	}
}

func checkRecoverBool[S comparable](t *testing.T, fixed func() st.Machine[S]) {
	t.Helper()
	t.Run("compiled", func(t *testing.T) {
		m := fixed()
		checkResults(t, m)
		checkSearch(t, m)
		if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	})
	t.Run("compare", func(t *testing.T) {
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
			m, err := st.ManagedFixture(cfg, RecoverBool)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.SharedMemory {
				// Shared memory adds read and write steps to both calls.
				checkSearch(t, m)
			} else {
				checkResults(t, m)
			}
		}
	})
}

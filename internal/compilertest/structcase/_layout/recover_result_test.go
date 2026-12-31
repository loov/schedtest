package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestRecoverBool(t *testing.T) {
	checkRecoverBool(t, snapshot_RecoverBool_machineSSA)
}

// Only index two returns normally. Zero panics explicitly, one
// divides by zero and three indexes past the end of the slice.
func resultLabel(call string, i int) string {
	if i == 2 {
		return call + " normal"
	}
	return call + " recovered"
}

func checkResults[S comparable](t *testing.T, m schedtest.Machine[S]) {
	t.Helper()
	for first := range 4 {
		for second := range 4 {
			path := []schedtest.Choice{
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
			if _, err := m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)}); err != nil {
				t.Fatal(path, err)
			}
		}
	}
}

func checkSearch[S comparable](t *testing.T, m schedtest.Machine[S]) {
	t.Helper()
	for _, opts := range []schedtest.Options{
		{}, {Exhaustive: true},
		{Reduction: schedtest.ReductionEntry, Verify: true},
		{Reduction: schedtest.ReductionPartialOrder, Verify: true},
		{Reduction: schedtest.ReductionDynamicOrder, Verify: true},
		{Reduction: schedtest.ReductionDPOR, Verify: true},
	} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 16 {
			t.Fatal(opts, got, err)
		}
	}
}

func checkRecoverBool[S comparable](t *testing.T, fixed func() schedtest.Machine[S]) {
	t.Helper()
	t.Run("compiled", func(t *testing.T) {
		m := fixed()
		checkResults(t, m)
		checkSearch(t, m)
		if got, err := m.Explore(schedtest.Options{Compact: true, Audit: true}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	})
	t.Run("compare", func(t *testing.T) {
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
			m, err := schedtest.ManagedFixture(cfg, RecoverBool)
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

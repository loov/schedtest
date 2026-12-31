package boundary

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseStorage(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(count)
		if err != nil {
			t.Fatal(err)
		}
		if m.StorageBytes == nil || m.StorageBytes() == 0 {
			t.Fatal("missing initial state accounting")
		}
		initial := m.StorageBytes()
		want := m.Search(t, schedtest.Options{})
		if m.StorageBytes() != initial {
			t.Fatal("ordinary typed search retained state IDs")
		}
		got, err := m.Explore(schedtest.Options{MaxBytes: initial})
		if err != schedtest.ErrStorageLimit || got.Complete || m.StorageBytes() <= initial {
			t.Fatal(got, err, m.StorageBytes())
		}

		// The same states reached in later searches reuse their IDs.
		var reports []schedtest.StorageStats
		opts := schedtest.Options{Storage: func(s schedtest.StorageStats) { reports = append(reports, s) }}
		for range 2 {
			if got := m.Search(t, opts); got != want {
				t.Fatal(got, want)
			}
		}
		if len(reports) != 2 || reports[0] != reports[1] || reports[0].Snapshots != m.StorageBytes() {
			t.Fatal(reports, m.StorageBytes())
		}
		if got := schedtest.Check(t, count, opts); got != want || len(reports) != 3 || reports[2] != reports[0] {
			t.Fatal(got, reports)
		}

		fresh, err := schedtest.CompileCase(3, func(s *schedtest.Scenario, n int) {
			s.Go("pick", func(a *schedtest.Actor) { a.Choose("pick", n) })
		})
		if err != nil {
			t.Fatal(err)
		}
		initial = fresh.StorageBytes()
		for range 4 {
			t.Run("reader", func(t *testing.T) {
				t.Parallel()
				var bytes int64
				fresh.Search(t, schedtest.Options{Storage: func(s schedtest.StorageStats) { bytes = s.Snapshots }})
				if bytes <= initial || fresh.StorageBytes() < bytes {
					t.Fatal(bytes, fresh.StorageBytes())
				}
			})
		}
	})
}

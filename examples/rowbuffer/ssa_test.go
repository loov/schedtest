package rowbuffer

import (
	"testing"

	"github.com/loov/schedtest"
)

// transferSSA exercises the same readers and writers as Transfer through
// their original methods, without relying on the generated API.
func transferSSA(s *schedtest.Scenario) {
	b := NewBuffer()
	s.Group("writer", 2, func(*schedtest.Actor) { b.Write() })
	s.Group("reader", 2, func(*schedtest.Actor) { b.Read() })
}

// Asking for storage or a checkpoint keeps the search on public state
// IDs. It must visit the same graph as the direct typed search.
func TestTransferCheckpoint(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		m, err := schedtest.Compile(transferSSA)
		if err != nil {
			t.Fatal(err)
		}
		want, err := m.Explore(schedtest.Options{})
		if err != nil || !want.Complete || want.States != 1387 || want.Steps != 4332 || want.Runs != 2946 {
			t.Fatal(want, err)
		}
		cp := &schedtest.Checkpoint{ID: "transfer"}
		var steps, runs int
		for {
			got, err := m.Explore(schedtest.Options{Checkpoint: cp, MaxRuns: 500})
			if err != nil || got.Runs == 0 || got.Runs > 500 || runs+got.Runs > want.Runs || got.Complete != cp.Done() {
				t.Fatal(got, err)
			}
			steps += got.Steps
			runs += got.Runs
			if cp.Done() {
				if got.States != want.States || steps != want.Steps || runs != want.Runs {
					t.Fatal(got, steps, runs)
				}
				break
			}
			data, err := cp.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			cp = &schedtest.Checkpoint{ID: cp.ID}
			if err := cp.UnmarshalBinary(data); err != nil {
				t.Fatal(err)
			}
		}
		var storage schedtest.StorageStats
		got, err := m.Explore(schedtest.Options{Storage: func(s schedtest.StorageStats) { storage = s }})
		if err != nil || got != want || storage.Snapshots == 0 || storage.Snapshots != m.StorageBytes() {
			t.Fatal(got, err, storage)
		}
	})
}

// Time a fresh machine and its first complete search, including any
// allocations needed to expose state IDs. The package is already loaded.
func BenchmarkTransferFirst(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) { firstTransfer(b, true) })
}

// BenchmarkTransferModel measures the same graph with the default model.
func BenchmarkTransferModel(b *testing.B) {
	firstTransfer(b, false)
}

func firstTransfer(b *testing.B, compiled bool) {
	if _, err := schedtest.Compile(transferSSA); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"direct", "compact", "storage", "checkpoint"} {
		if !compiled && mode == "compact" {
			continue
		}
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			var stats schedtest.Stats
			for b.Loop() {
				m, err := schedtest.Compile(transferSSA)
				if err != nil {
					b.Fatal(err)
				}
				var opts schedtest.Options
				switch mode {
				case "compact":
					opts.Compact = true
				case "storage":
					opts.Storage = func(schedtest.StorageStats) {}
				case "checkpoint":
					opts.Checkpoint = &schedtest.Checkpoint{ID: "transfer"}
				}
				stats, err = m.Explore(opts)
				if err != nil || !stats.Complete || stats.States != 1387 || stats.Steps != 4332 || stats.Runs != 2946 {
					b.Fatal(stats, err)
				}
			}
			b.ReportMetric(float64(stats.Steps), "steps/op")
		})
	}
}

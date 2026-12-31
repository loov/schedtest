package rowbuffer

import (
	"testing"

	"github.com/loov/schedtest"
)

// transferFixed exercises the same readers and writers as Transfer without
// the invariant or terminal check.
func transferFixed(s *schedtest.Scenario) {
	b := NewBuffer()
	s.Group("writer", 2, func(*schedtest.Actor) { b.Write() })
	s.Group("reader", 2, func(*schedtest.Actor) { b.Read() })
}

// Asking for storage or a checkpoint keeps the search on public state
// IDs. It must visit the same graph as the direct typed search.
func TestTransferCheckpoint(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(transferFixed)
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

// BenchmarkTransferManaged forces managed frames with an instruction limit.
func BenchmarkTransferManaged(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) { firstTransfer(b, false) })
}

func firstTransfer(b *testing.B, fixed bool) {
	cfg := schedtest.ModelConfig{}
	if !fixed {
		cfg.MaxInstructions = 10000
	}
	if _, err := cfg.Compile(transferFixed); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"direct", "compact", "storage", "checkpoint"} {
		if !fixed && mode == "compact" {
			continue
		}
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			var stats schedtest.Stats
			for b.Loop() {
				m, err := cfg.Compile(transferFixed)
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

// Compare both groups with the managed model at every reachable state.
// The two sorts may choose different representatives of the same orbit.
func TestTransferSymmetry(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		fixed, err := schedtest.Compile(transferFixed)
		if err != nil {
			t.Fatal(err)
		}
		managed, err := (schedtest.ModelConfig{MaxInstructions: 10000}).Compile(transferFixed)
		if err != nil {
			t.Fatal(err)
		}
		if fixed.Canonical == nil || fixed.Representative == nil || managed.Canonical == nil || managed.Representative == nil {
			t.Fatal("missing symmetry")
		}
		per := fixed.StorageBytes()
		type correspondence map[schedtest.ModelState]schedtest.ModelState
		states, back := correspondence{}, correspondence{}
		keys, reverse := correspondence{}, correspondence{}
		var steps int
		var walk func(schedtest.ModelState, schedtest.ModelState)
		walk = func(x, y schedtest.ModelState) {
			if prev, ok := states[x]; ok {
				if prev != y {
					t.Fatal("extra merge", x, prev, y)
				}
				return
			}
			if prev, ok := back[y]; ok {
				t.Fatal("lost merge", y, prev, x)
			}
			states[x], back[y] = y, x
			a, b := fixed.Canonical(x), managed.Canonical(y)
			if prev, ok := keys[a]; ok && prev != b {
				t.Fatal("extra symmetry", x, y)
			}
			if prev, ok := reverse[b]; ok && prev != a {
				t.Fatal("lost symmetry", x, y)
			}
			keys[a], reverse[b] = b, a
			if fixed.Check(x) != nil || managed.Check(y) != nil {
				t.Fatal("failed transfer", x, y)
			}
			for actor := range fixed.Actors {
				if fixed.Representative(x, actor) != managed.Representative(y, actor) {
					t.Fatal("representative", x, y, actor)
				}
				label, n := fixed.Offer(x, actor)
				other, m := managed.Offer(y, actor)
				if n != m || n > 0 && label != other {
					t.Fatal(x, y, actor, label, n, other, m)
				}
				for v := range n {
					steps++
					c := schedtest.Choice{Actor: actor, Variant: v, Label: label}
					walk(fixed.Resume(x, c), managed.Resume(y, c))
				}
			}
		}
		walk(fixed.Initial, managed.Initial)
		if len(states) != 1388 || steps != 4332 || len(keys) >= len(states) {
			t.Fatal(len(states), steps, len(keys))
		}
		if fixed.StorageBytes() != int64(len(states))*per {
			t.Fatal("unexpected typed storage", fixed.StorageBytes(), per)
		}
		for _, compact := range []bool{false, true} {
			got, err := fixed.Explore(schedtest.Options{Symmetry: true, Compact: compact})
			if err != nil || !got.Complete || got.States != len(keys)-1 {
				t.Fatal(compact, got, err, len(keys))
			}
		}
	})
}

package indexed

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestLatency compares histogram exploration with copying, indexed writes and
// replay.
func TestLatency(t *testing.T) {
	m := newLatency()
	copyStats := m.Test(t, schedtest.Options{})
	indexed := m.Test(t, schedtest.Options{Compact: true, Audit: true})
	replay := m.Replay(t, schedtest.Options{Exact: true})
	if copyStats != indexed || copyStats.States != 1014 || replay.States != copyStats.States || replay.Runs != copyStats.Runs {
		t.Fatal(copyStats, indexed, replay)
	}
}

// BenchmarkLatency measures the cost of copying, rescanning or tracking the
// changed buckets.
func BenchmarkLatency(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m, err := schedtest.Compile(Latency)
		if err != nil {
			b.Fatal(err)
		}
		measure := func(name string, search func(testing.TB, schedtest.Options) schedtest.Stats, compact bool) {
			b.Run(name, func(b *testing.B) {
				b.ReportAllocs()
				opts := schedtest.Options{Compact: compact}
				for b.Loop() {
					if stats := search(b, opts); !stats.Complete || stats.States != 1014 {
						b.Fatal(stats)
					}
				}
			})
		}
		// Only the saved plan exposes the mutation hook. Disable index
		// tracking there to keep a full rescan as the control.
		plan := newLatency()
		plan.Mutation.ApplyTracked = nil
		measure("copy", m.Search, false)
		measure("rescan", plan.Search, true)
		measure("indexed", m.Search, true)
	})
}

// TestInvariantOverride checks that both search modes honor a replaced or
// disabled histogram invariant.
func TestInvariantOverride(t *testing.T) {
	m := newLatency()
	m.Initial.World.status = "served"
	for _, compact := range []bool{false, true} {
		opts := schedtest.Options{Compact: compact}
		if _, err := m.Explore(opts); err == nil {
			t.Fatal("missed a status without a recorded request", opts)
		}
		changed := m
		changed.Check = nil
		if _, err := changed.Explore(opts); err != nil {
			t.Fatal(err)
		}
		calls := 0
		changed.Check = func(s latencyState) error { calls++; return nil }
		st, err := changed.Explore(opts)
		if err != nil || calls == 0 || calls != st.Steps {
			t.Fatal(st, err, calls)
		}
	}
}

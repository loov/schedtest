package indexed

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestLatency checks both journal modes against full copies.
func TestLatency(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		m, err := schedtest.Compile(Latency)
		if err != nil {
			t.Fatal(err)
		}
		want := m.Search(t, schedtest.Options{})
		if !want.Complete || want.States != 1014 || want.Steps != 2994 || want.Runs != 1990 {
			t.Fatal(want)
		}
		for _, rescan := range []bool{false, true} {
			got := m.Search(t, schedtest.Options{Compact: true, Audit: true, Rescan: rescan})
			if got != want {
				t.Fatal(rescan, got, want)
			}
		}
	})
}

// BenchmarkLatency measures the cost of copying, rescanning or tracking the
// changed buckets.
func BenchmarkLatency(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m, err := schedtest.Compile(Latency)
		if err != nil {
			b.Fatal(err)
		}
		measure := func(name string, opts schedtest.Options) {
			b.Run(name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if stats := m.Search(b, opts); !stats.Complete || stats.States != 1014 {
						b.Fatal(stats)
					}
				}
			})
		}
		measure("copy", schedtest.Options{})
		measure("rescan", schedtest.Options{Compact: true, Rescan: true})
		measure("indexed", schedtest.Options{Compact: true})
	})
}

// TestInvariantOverride checks that both search modes honor a replaced or
// disabled histogram invariant.
func TestInvariantOverride(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) { recordRequests(s, "served") })
		if err != nil {
			t.Fatal(err)
		}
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
			changed.Check = func(s schedtest.ModelState) error { calls++; return nil }
			st, err := changed.Explore(opts)
			if err != nil || calls == 0 || calls != st.Steps {
				t.Fatal(st, err, calls)
			}
		}
	})
}

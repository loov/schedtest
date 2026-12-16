package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

// Each actor has eight positions. All 4096 combinations can share the
// same small set of continuations, regardless of traversal order.
func snapshotGrid(s *schedtest.Scenario) {
	s.Group("actor", 4, func(a *schedtest.Actor) {
		for range 6 {
			a.Step("move")
		}
	})
}

func TestSnapshotRetention(t *testing.T) {
	m, err := schedtest.Compile(snapshotGrid)
	if err != nil {
		t.Fatal(err)
	}
	start := m.StorageBytes()
	step := schedtest.Choice{Actor: 0, Label: "actor"}
	first := m.Resume(m.Initial, step)
	stats := m.Search(t, schedtest.Options{})
	if !stats.Complete || stats.States != 4095 {
		t.Fatal(stats)
	}
	if n := (m.StorageBytes() - start) / int64(stats.States); n > 200 {
		t.Fatalf("retained %d bytes per state", n)
	}
	size := m.StorageBytes()
	if got := m.Resume(m.Initial, step); got != first {
		t.Fatal("state ID changed", got, first)
	}
	if label, n := m.Offer(first, 0); label != "move" || n != 1 {
		t.Fatal(label, n)
	}
	again := m.Search(t, schedtest.Options{Workers: 2})
	if !again.Complete || again.States != stats.States || again.Steps != stats.Steps || m.StorageBytes() != size {
		t.Fatal("parallel traversal differed", stats, again, size, m.StorageBytes())
	}
}

func BenchmarkSnapshotRetention(b *testing.B) {
	for b.Loop() {
		m, err := schedtest.Compile(snapshotGrid)
		if err != nil {
			b.Fatal(err)
		}
		start := m.StorageBytes()
		stats, err := m.Explore(schedtest.Options{})
		if err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(m.StorageBytes()-start)/float64(stats.States), "B/state")
	}
}

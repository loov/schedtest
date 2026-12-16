package indexed

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestLatency(t *testing.T) {
	m := newLatency()
	copyStats := m.Test(t, schedtest.Options{})
	indexed := m.Test(t, schedtest.Options{Compact: true, Audit: true})
	replay := m.Test(t, schedtest.Options{Exact: true, Replay: true})
	if copyStats != indexed || copyStats.States != 1014 || replay.States != copyStats.States || replay.Runs != copyStats.Runs {
		t.Fatal(copyStats, indexed, replay)
	}
}

func BenchmarkLatency(b *testing.B) {
	for _, name := range []string{"copy", "rescan", "indexed"} {
		m := newLatency()
		if name == "rescan" {
			m.Mutation.ApplyTracked = nil
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				m.Search(b, schedtest.Options{Compact: name != "copy"})
			}
		})
	}
}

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

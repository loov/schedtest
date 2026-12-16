package indexed

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestWrites(t *testing.T) {
	m := newWrites()
	copyStats := schedtest.Test(t, m)
	indexed := schedtest.Test(t, m, schedtest.Compact, schedtest.Audit)
	replay := schedtest.Test(t, m, schedtest.Exact, schedtest.Replay)
	if copyStats != indexed || copyStats.States != 1014 || replay.States != copyStats.States || replay.Runs != copyStats.Runs {
		t.Fatal(copyStats, indexed, replay)
	}
}

func BenchmarkWrites(b *testing.B) {
	for _, name := range []string{"copy", "rescan", "indexed"} {
		m := newWrites()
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
	m := newWrites()
	m.Initial.World.marker = "done"
	for _, compact := range []bool{false, true} {
		opts := schedtest.Options{Compact: compact}
		if _, err := m.Explore(opts); err == nil {
			t.Fatal("missed invalid marker", opts)
		}
		changed := m
		changed.Check = nil
		if _, err := changed.Explore(opts); err != nil {
			t.Fatal(err)
		}
		calls := 0
		changed.Check = func(s writesState) error { calls++; return nil }
		st, err := changed.Explore(opts)
		if err != nil || calls == 0 || calls != st.Steps {
			t.Fatal(st, err, calls)
		}
	}
}

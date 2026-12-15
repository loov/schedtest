package indexed

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestWrites(t *testing.T) {
	m := NewWrites()
	copyStats := schedtest.Test(t, m)
	indexed := schedtest.Test(t, m, schedtest.Compact, schedtest.Audit)
	replay := schedtest.Test(t, m, schedtest.Exact, schedtest.Replay)
	if copyStats != indexed || copyStats.States != 719 || replay.States != copyStats.States || replay.Runs != copyStats.Runs {
		t.Fatal(copyStats, indexed, replay)
	}
}

func BenchmarkWrites(b *testing.B) {
	for _, name := range []string{"copy", "rescan", "indexed"} {
		m := NewWrites()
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

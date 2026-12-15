package race

import (
	"github.com/loov/schedtest"
	"testing"
)

func TestGenerated(t *testing.T) {
	p := NewCounter()
	a, b := schedtest.Test(t, p), schedtest.Test(t, p, schedtest.Replay)
	if a.States != 1120 || a.Runs != 1688 || a.States != b.States || a.Runs != b.Runs {
		t.Fatal(a, b)
	}
}

func BenchmarkCounter(b *testing.B) {
	p := NewCounter()
	b.ReportAllocs()
	for b.Loop() {
		p.Search(b, schedtest.Options{})
	}
}

package race

import (
	"errors"
	"github.com/loov/schedtest"
	"strings"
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

func TestShorter(t *testing.T) {
	p := NewCounter()
	p.Check = func(s CounterState) error {
		if s.World.count != s.World.writes {
			return schedtest.Violation("lost update")
		}
		return nil
	}
	_, err := p.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.Shorter) != 6 || !strings.Contains(f.Details, "increment actors.go:") || !strings.Contains(f.Details, "World.count=") {
		t.Fatal(err)
	}
	_, err = p.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Shorter)})
	if !errors.Is(err, schedtest.Violation("lost update")) {
		t.Fatal(err)
	}
}

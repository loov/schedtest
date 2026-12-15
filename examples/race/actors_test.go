package race

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/loov/schedtest"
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

func TestSymmetry(t *testing.T) {
	p := NewCounter()
	var outcomes [5]bool
	p.Check = func(s CounterState) error {
		if s.World.writes == 4 {
			outcomes[s.World.count] = true
		}
		return nil
	}
	stats := schedtest.Test(t, p, schedtest.Symmetry)
	if stats.States != 119 || stats.Steps != 274 || outcomes != [5]bool{false, true, true, true, true} {
		t.Fatal(stats, outcomes)
	}
}

func BenchmarkSymmetry(b *testing.B) {
	p := NewCounter()
	b.ReportAllocs()
	for b.Loop() {
		p.Search(b, schedtest.Options{Symmetry: true})
	}
}

func TestPartialOrder(t *testing.T) {
	p := NewCounter()
	var seen map[CounterState]bool
	p.Check = func(s CounterState) error { seen[s] = true; return nil }
	explore := func(o schedtest.Options) (map[CounterState]bool, schedtest.Stats) {
		seen = make(map[CounterState]bool)
		st := p.Search(t, o)
		return seen, st
	}
	all, full := explore(schedtest.Options{Exhaustive: true})
	reduced, st := explore(schedtest.Options{PartialOrder: true})
	t.Log(full, st)
	if !maps.Equal(all, reduced) || st.Steps >= 2804 {
		t.Fatal(full, st)
	}
}

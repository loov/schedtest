package race

import (
	"errors"
	"maps"
	"slices"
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
	if stats.States != 119 || stats.Steps != 202 || outcomes != [5]bool{false, true, true, true, true} {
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

func BenchmarkPartialOrder(b *testing.B) {
	p := NewCounter()
	b.ReportAllocs()
	for b.Loop() {
		p.Search(b, schedtest.Options{PartialOrder: true})
	}
}

func BenchmarkWorkers(b *testing.B) {
	p := NewCounter()
	b.ReportAllocs()
	for b.Loop() {
		p.Search(b, schedtest.Options{Workers: 4})
	}
}

func TestConflictingWrites(t *testing.T) {
	p := NewOverwrite()
	for i := range 2 {
		if p.Access(p.Initial, i).Write&1 == 0 {
			t.Errorf("actor %d missing x write", i)
		}
	}
	for _, o := range []schedtest.Options{{Exhaustive: true}, {PartialOrder: true}} {
		_, err := p.Explore(o)
		var f *schedtest.Failure
		if !errors.As(err, &f) || schedtest.Schedule(f.Path) != "1,0" {
			t.Fatal(o, err)
		}
	}
}

func TestConfiguredReplay(t *testing.T) {
	p := NewCounter()
	p.Initial.World.count = 8
	var got []CounterState
	p.Check = func(s CounterState) error { got = append(got, s); return nil }
	opts := schedtest.WithOptions(schedtest.Options{Schedule: "0,1,1,1,0,0"})
	schedtest.Test(t, p, opts)
	want := got
	got = nil
	schedtest.Test(t, p, opts, schedtest.Replay)
	if len(want) != 6 || !slices.Equal(got, want) {
		t.Fatal(got, want)
	}
}

func TestCompact(t *testing.T) {
	p := NewCounter()
	var seen []CounterState
	p.Check = func(s CounterState) error { seen = append(seen, s); return nil }
	want := p.Search(t, schedtest.Options{})
	states := seen
	seen = nil
	got := schedtest.Test(t, p, schedtest.Compact)
	if got != want || !slices.Equal(states, seen) {
		t.Fatal(got, want)
	}
}

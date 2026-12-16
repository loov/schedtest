package race

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestGenerated(t *testing.T) {
	p := newPageHits()
	measure := func(name string, run func() schedtest.Stats) schedtest.Stats {
		start := time.Now()
		st := run()
		t.Logf("%s: %d states, %d steps in %s", name, st.States, st.Steps, time.Since(start))
		if !st.Complete {
			t.Fatalf("%s: incomplete search", name)
		}
		return st
	}
	a := measure("generated", func() schedtest.Stats { return p.Test(t, schedtest.Options{}) })
	b := measure("replay", func() schedtest.Stats { return p.Replay(t, schedtest.Options{}) })
	start := time.Now()
	m, err := schedtest.Compile(PageHits)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("compile: %s", time.Since(start))
	// The interpreter also schedules entry into each actor.
	got := measure("model", func() schedtest.Stats { return m.Search(t, schedtest.Options{}) })
	if m.CompiledBlocks > 0 {
		t.Logf("%d compiled blocks", m.CompiledBlocks)
		interp, err := (schedtest.ModelConfig{Interpret: true}).Compile(PageHits)
		if err != nil {
			t.Fatal(err)
		}
		want := measure("interpreter", func() schedtest.Stats { return interp.Search(t, schedtest.Options{}) })
		if got != want || interp.CompiledBlocks != 0 {
			t.Fatal(got, want)
		}
	}
	if a.States != 1120 || a.Runs != 1688 || a.States != b.States || a.Runs != b.Runs {
		t.Fatal(a, b)
	}
}

func BenchmarkPageHits(b *testing.B) {
	p := newPageHits()
	b.ReportAllocs()
	for b.Loop() {
		p.Search(b, schedtest.Options{})
	}
}

func TestLostHit(t *testing.T) {
	p := newPageHits()
	p.Check = func(s pageHitsState) error {
		if s.World.hits != s.World.served {
			return schedtest.Violation("lost hit")
		}
		return nil
	}
	_, err := p.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.Shorter) != 6 || !strings.Contains(f.Details, "handler race_sched_test.go:") || !strings.Contains(f.Details, "World.hits=") {
		t.Fatal(err)
	}
	_, err = p.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Reproducer())})
	if !errors.Is(err, schedtest.Violation("lost hit")) {
		t.Fatal(err)
	}
}

func TestSymmetry(t *testing.T) {
	p := newPageHits()
	var outcomes [5]bool
	p.Check = func(s pageHitsState) error {
		if s.World.served == 4 {
			outcomes[s.World.hits] = true
		}
		return nil
	}
	stats := p.Test(t, schedtest.Options{Symmetry: true})
	if stats.States != 119 || stats.Steps != 202 || outcomes != [5]bool{false, true, true, true, true} {
		t.Fatal(stats, outcomes)
	}
}

func BenchmarkSymmetry(b *testing.B) {
	p := newPageHits()
	b.ReportAllocs()
	for b.Loop() {
		p.Search(b, schedtest.Options{Symmetry: true})
	}
}

func TestPartialOrder(t *testing.T) {
	p := newPageHits()
	var seen map[pageHitsState]bool
	p.Check = func(s pageHitsState) error { seen[s] = true; return nil }
	explore := func(o schedtest.Options) (map[pageHitsState]bool, schedtest.Stats) {
		seen = make(map[pageHitsState]bool)
		st := p.Search(t, o)
		return seen, st
	}
	all, full := explore(schedtest.Options{Exhaustive: true})
	reduced, st := explore(schedtest.Options{Reduction: schedtest.ReductionPartialOrder})
	t.Log(full, st)
	if !maps.Equal(all, reduced) || st.Steps >= 2804 {
		t.Fatal(full, st)
	}
}

func BenchmarkPartialOrder(b *testing.B) {
	p := newPageHits()
	b.ReportAllocs()
	for b.Loop() {
		p.Search(b, schedtest.Options{Reduction: schedtest.ReductionPartialOrder})
	}
}

func BenchmarkWorkers(b *testing.B) {
	p := newPageHits()
	b.ReportAllocs()
	for b.Loop() {
		p.Search(b, schedtest.Options{Workers: 4})
	}
}

func TestRestoreConflicts(t *testing.T) {
	p := newRestore()
	for i := range 2 {
		if p.Access(p.Initial, i).Write&1 == 0 {
			t.Errorf("actor %d missing hits write", i)
		}
	}
	for _, o := range []schedtest.Options{{Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder}} {
		_, err := p.Explore(o)
		var f *schedtest.Failure
		if !errors.As(err, &f) || schedtest.Schedule(f.Path) != "1,0" {
			t.Fatal(o, err)
		}
	}
}

func TestConfiguredReplay(t *testing.T) {
	p := newPageHits()
	p.Initial.World.hits = 8
	var got []pageHitsState
	p.Check = func(s pageHitsState) error { got = append(got, s); return nil }
	opts := schedtest.Options{Schedule: "0,1,1,1,0,0"}
	p.Test(t, opts)
	want := got
	got = nil
	p.Replay(t, opts)
	if len(want) != 6 || !slices.Equal(got, want) {
		t.Fatal(got, want)
	}
}

func TestCompact(t *testing.T) {
	p := newPageHits()
	var seen []pageHitsState
	p.Check = func(s pageHitsState) error { seen = append(seen, s); return nil }
	want := p.Search(t, schedtest.Options{})
	states := seen
	seen = nil
	got := p.Test(t, schedtest.Options{Compact: true})
	if got != want || !slices.Equal(states, seen) {
		t.Fatal(got, want)
	}
}

func TestCheck(t *testing.T) {
	got := schedtest.Check(t, PageHits, schedtest.Options{})
	if want := newPageHits().Test(t, schedtest.Options{}); got != want {
		t.Fatal(got, want)
	}
}

func TestRegisteredReplay(t *testing.T) {
	opts := schedtest.Options{Schedule: "0,1,0,1"}
	got := schedtest.Replay(t, PageHits, opts)
	if want := newPageHits().Replay(t, opts); got != want || got.Steps != 4 {
		t.Fatal(got, want)
	}
}

func TestInlineCheck(t *testing.T) {
	got := schedtest.Check(t, func(s *schedtest.Scenario) {
		ch := make(chan int)
		s.Go("", func(*schedtest.Actor) { ch <- 3 })
		s.Go("", func(*schedtest.Actor) {
			if <-ch != 3 {
				panic("wrong value")
			}
		})
	}, schedtest.Options{})
	if !got.Complete || got.States == 0 {
		t.Fatal(got)
	}
}

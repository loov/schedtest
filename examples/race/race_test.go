package race

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestGenerated compares generated search with replay and checks that the
// interpreter, with and without compiled blocks, visits the same states and
// steps as the generated plan. docs/architecture.md quotes these counts.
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
	t.Logf("compile: %s, %d compiled blocks", time.Since(start), m.CompiledBlocks)
	got := measure("model", func() schedtest.Stats { return m.Search(t, schedtest.Options{}) })
	interp, err := (schedtest.ModelConfig{Interpret: true}).Compile(PageHits)
	if err != nil {
		t.Fatal(err)
	}
	want := measure("interpreter", func() schedtest.Stats { return interp.Search(t, schedtest.Options{}) })
	if got != want || interp.CompiledBlocks != 0 {
		t.Fatal(got, want)
	}
	if a.States != got.States || a.Steps != got.Steps {
		t.Fatal("generated", a, "interpreted", got)
	}
	if a.Runs != 1688 || a.States != b.States || a.Runs != b.Runs {
		t.Fatal(a, b)
	}
	doc, err := os.ReadFile("../../docs/architecture.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]schedtest.Stats{"Generated": a, "Interpreted": got, "Native replay of the generated plan": b} {
		row := fmt.Sprintf("| %s | %s | %s |", name, thousands(st.States), thousands(st.Steps))
		if !strings.Contains(string(doc), row) {
			t.Errorf("docs/architecture.md lacks %q", row)
		}
	}
}

// thousands formats n with comma separators as in the documentation tables.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// BenchmarkPageHits measures the cost of exploring four competing hit
// counters.
func BenchmarkPageHits(b *testing.B) {
	benchmarkPageHits(b, schedtest.Options{})
}

func benchmarkPageHits(b *testing.B, opts schedtest.Options) {
	b.Helper()
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m, err := schedtest.Compile(PageHits)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			stats := m.Search(b, opts)
			if !stats.Complete || stats.SymmetryDropped != "" {
				b.Fatal(stats)
			}
		}
	})
}

// TestLostHit checks that a lost update yields a short replayable schedule
// with source and field details.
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
	if !errors.As(err, &f) || len(f.Shorter) != 6 || !strings.Contains(f.Details, "handler[") || !strings.Contains(f.Details, " ./race_sched_test.go:") || !strings.Contains(f.Details, "World.hits=") {
		t.Fatal(err)
	}
	_, err = p.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Reproducer())})
	if !errors.Is(err, schedtest.Violation("lost hit")) {
		t.Fatal(err)
	}
}

// TestSymmetry checks that grouping equivalent handlers preserves all four
// possible final counts.
func TestSymmetry(t *testing.T) {
	p := newPageHits()
	var outcomes [5]bool
	// The symmetry check also probes states outside the reduced search.
	// Only the paths that search traced count towards its outcomes.
	stats := p.Test(t, schedtest.Options{Symmetry: true, Trace: func(path []schedtest.Choice) {
		s := p.Initial
		for _, c := range path {
			s = p.Resume(s, c)
		}
		if s.World.served == 4 {
			outcomes[s.World.hits] = true
		}
	}})
	if stats.States != 119 || stats.Steps != 202 || outcomes != [5]bool{false, true, true, true, true} {
		t.Fatal(stats, outcomes)
	}
}

// TestWrongSymmetry makes the key of the plan leave out what a handler read, so
// that it merges states which lead to different counts.
func TestWrongSymmetry(t *testing.T) {
	p := newPageHits()
	want := p.Test(t, schedtest.Options{})
	key := p.Canonical
	p.Canonical = func(s pageHitsState) pageHitsState {
		for i := range s.A0 {
			s.A0[i].V0_seen = 0
		}
		return key(s)
	}
	got := p.Test(t, schedtest.Options{Symmetry: true})
	if got.SymmetryDropped == "" || got.States != want.States || !got.Complete {
		t.Fatalf("%+v, want %+v", got, want)
	}
}

// BenchmarkSymmetry measures search with interchangeable request handlers.
func BenchmarkSymmetry(b *testing.B) {
	benchmarkPageHits(b, schedtest.Options{Symmetry: true})
}

// TestPartialOrder checks that skipping independent orderings preserves the
// reachable states.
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
	if !maps.Equal(all, reduced) || st.Steps >= full.Steps {
		t.Fatal(full, st)
	}
}

// BenchmarkPartialOrder measures the cost of exploring dependent handler
// orderings.
func BenchmarkPartialOrder(b *testing.B) {
	benchmarkPageHits(b, schedtest.Options{Reduction: schedtest.ReductionPartialOrder})
}

// BenchmarkWorkers measures page-hit exploration with four search workers.
func BenchmarkWorkers(b *testing.B) {
	benchmarkPageHits(b, schedtest.Options{Workers: 4})
}

// TestRestoreConflicts checks that restoring a count conflicts with recording
// hits and exposes the overwrite.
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

// TestConfiguredReplay checks that replay follows the configured choices in
// order.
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

// TestCompact compares the states visited by copying and rollback in traversal
// order.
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

// TestCheck compares the registered scenario with a direct call to its
// generated plan.
func TestCheck(t *testing.T) {
	got := schedtest.Check(t, PageHits, schedtest.Options{})
	if want := newPageHits().Test(t, schedtest.Options{}); got != want {
		t.Fatal(got, want)
	}
}

// TestRegisteredReplay checks that registered replay honors the same schedule
// prefix as the generated plan.
func TestRegisteredReplay(t *testing.T) {
	opts := schedtest.Options{Schedule: "0,1,0,1"}
	got := schedtest.Replay(t, PageHits, opts)
	if want := newPageHits().Replay(t, opts); got != want || got.Steps != 4 {
		t.Fatal(got, want)
	}
}

// TestInlineCheck runs a channel scenario declared directly inside the test.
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

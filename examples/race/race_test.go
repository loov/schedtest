package race

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func compile(t testing.TB, setup func(*schedtest.Scenario)) schedtest.Machine[schedtest.ModelState] {
	t.Helper()
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// BenchmarkPageHits measures the cost of exploring four competing hit
// counters.
func BenchmarkPageHits(b *testing.B) {
	benchmarkPageHits(b, schedtest.Options{})
}

func benchmarkPageHits(b *testing.B, opts schedtest.Options) {
	b.Helper()
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m := compile(b, PageHits)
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
	schedtest.Run(t, func(t *testing.T) {
		p := compile(t, PageHits)
		exact, ok := schedtest.LookupPredicate(p, "all recorded")
		if !ok {
			t.Fatal("missing hit predicate")
		}
		check := p.Check
		p.Check = func(id schedtest.ModelState) error {
			if err := check(id); err != nil {
				return err
			}
			if !exact(id) {
				return schedtest.Violation("lost hit")
			}
			return nil
		}
		_, err := p.Explore(schedtest.Options{})
		var f *schedtest.Failure
		if !errors.As(err, &f) || len(f.Shorter) != 6 || !strings.Contains(f.Details, "handler[") || !strings.Contains(f.Details, " ./race_sched_test.go:") || !strings.Contains(f.Details, "hits=") {
			t.Fatal(err)
		}
		_, err = p.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Reproducer())})
		if !errors.As(err, &f) || !errors.Is(err, schedtest.Violation("lost hit")) || len(f.Path) != 6 {
			t.Fatal(err)
		}
	})
}

// follow replays entry and step choices from a saved state.
func follow(m schedtest.Machine[schedtest.ModelState], actors ...int) schedtest.ModelState {
	s := m.Initial
	for _, id := range actors {
		label, n := m.Offer(s, id)
		if n != 1 {
			panic("expected a single enabled step")
		}
		s = m.Resume(s, schedtest.Choice{Actor: id, Label: label})
	}
	return s
}

// TestConfiguredReplay checks each state of a scheduled replay after
// one handler has already recorded a hit.
func TestConfiguredReplay(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m := compile(t, PageHits)
		m.Initial = follow(m, 2, 2, 2)
		actors := []int{0, 1, 1, 1, 0, 0}
		var want, got []schedtest.ModelState
		for i := range actors {
			want = append(want, follow(m, actors[:i+1]...))
		}
		check := m.Check
		m.Check = func(s schedtest.ModelState) error {
			got = append(got, s)
			return check(s)
		}
		stats := m.Search(t, schedtest.Options{Schedule: "0,1,1,1,0,0"})
		if stats.Complete || stats.Steps != len(actors) || !slices.Equal(got, want) {
			t.Fatal(stats, got, want)
		}
	})
}

// TestSymmetry checks that grouping equivalent handlers preserves all four
// possible final counts.
func TestSymmetry(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		p := compile(t, PageHits)
		var counts [4]func(schedtest.ModelState) bool
		for i := range counts {
			var ok bool
			counts[i], ok = schedtest.LookupPredicate(p, strconv.Itoa(i+1))
			if !ok {
				t.Fatal("missing predicate for", i+1, "hits")
			}
		}
		var outcomes [4]bool
		// Only the paths traced by the reduced search count. Verification
		// can probe other states as well.
		stats := p.Search(t, schedtest.Options{Symmetry: true, Trace: func(path []schedtest.Choice) {
			id := p.Initial
			for _, c := range path {
				id = p.Resume(id, c)
			}
			for i, holds := range counts {
				outcomes[i] = outcomes[i] || holds(id)
			}
		}})
		if stats.States != 119 || stats.Steps != 202 || outcomes != [4]bool{true, true, true, true} {
			t.Fatal(stats, outcomes)
		}
	})
}

// TestWrongSymmetry merges states that differ only in what one
// handler read before another stored its result.
func TestWrongSymmetry(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		p := compile(t, PageHits)
		want := p.Search(t, schedtest.Options{})
		key := p.Canonical
		before := key(follow(p, 0, 1, 1, 1))
		after := key(follow(p, 1, 1, 1, 0))
		if before == after {
			t.Fatal("lost the saved counter")
		}
		p.Canonical = func(s schedtest.ModelState) schedtest.ModelState {
			k := key(s)
			if k == after {
				return before
			}
			return k
		}
		got := p.Search(t, schedtest.Options{Symmetry: true})
		if got.SymmetryDropped == "" || got.States != want.States || !got.Complete {
			t.Fatalf("%+v, want %+v", got, want)
		}
	})
}

// BenchmarkSymmetry measures search with interchangeable request handlers.
func BenchmarkSymmetry(b *testing.B) {
	benchmarkPageHits(b, schedtest.Options{Symmetry: true})
}

// TestPartialOrder checks that skipping independent orderings preserves the
// reachable states.
func TestPartialOrder(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		p := compile(t, PageHits)
		var seen map[schedtest.ModelState]bool
		check := p.Check
		p.Check = func(s schedtest.ModelState) error {
			seen[s] = true
			return check(s)
		}
		explore := func(o schedtest.Options) (map[schedtest.ModelState]bool, schedtest.Stats) {
			seen = make(map[schedtest.ModelState]bool)
			st := p.Search(t, o)
			return seen, st
		}
		all, full := explore(schedtest.Options{Exhaustive: true})
		reduced, st := explore(schedtest.Options{Reduction: schedtest.ReductionPartialOrder})
		t.Log(full, st)
		if !maps.Equal(all, reduced) || st.Steps >= full.Steps {
			t.Fatal(full, st)
		}
	})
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
	schedtest.Run(t, func(t *testing.T) {
		p := compile(t, Restore)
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
	})
}

// TestCompact compares the states visited by copying and rollback in traversal
// order.
func TestCompact(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		p := compile(t, PageHits)
		var seen []schedtest.ModelState
		check := p.Check
		p.Check = func(s schedtest.ModelState) error {
			seen = append(seen, s)
			return check(s)
		}
		want := p.Search(t, schedtest.Options{})
		states := seen
		seen = nil
		got := p.Search(t, schedtest.Options{Compact: true})
		if got != want || !slices.Equal(states, seen) {
			t.Fatal(got, want)
		}
	})
}

// TestCheck checks the public scenario entry against the compiled machine
// and the counts in the historical graph comparison.
func TestCheck(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		got := schedtest.Check(t, PageHits, schedtest.Options{})
		want := compile(t, PageHits).Search(t, schedtest.Options{})
		if got != want || !got.Complete || got.States != 1120 || got.Steps != 2804 || got.Runs != 1688 {
			t.Fatal(got, want)
		}
	})
}

// TestInlineCheck runs a channel scenario declared directly inside the test.
func TestInlineCheck(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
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
	})
}

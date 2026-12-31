package native

import (
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// TestAuditEncoder detects an omitted local when identical gates lead to
// different results.
func TestAuditEncoder(t *testing.T) {
	// Two paths reach the same gates, but the omitted local changes the next result.
	_, err := searchPaths(t, func(r *Scheduler) {
		var value int
		r.Go(func(a *Actor) {
			n := a.Choose("pick", 2)
			if a.Step("apply") {
				value = n
			}
		})
		r.State = func(s *State) { s.Int(value) }
	}, Options{Audit: true})
	if err == nil || !strings.Contains(err.Error(), "inconsistent successor") {
		t.Fatalf("missing state went undetected: %v", err)
	}
	requireMultipleRuns(t, err)
}
func TestAuditChoices(t *testing.T) {
	_, err := searchPaths(t, func(r *Scheduler) {
		var armed bool
		r.Go(func(a *Actor) {
			armed = a.Choose("pick", 2) == 1
			a.Step("apply")
		})
		r.State = func(*State) {}
		r.Delay = func() time.Duration {
			if armed {
				return time.Second
			}
			return 0
		}
	}, Options{Audit: true})
	if err == nil || !strings.Contains(err.Error(), "inconsistent choices") {
		t.Fatal(err)
	}
	requireMultipleRuns(t, err)
}

// An audit can observe the conflicting successors of a loop in a
// single run, even when it first reaches that loop on a later path.
func TestReplayAuditLoop(t *testing.T) {
	setup := func(r *Scheduler) {
		r.Go(func(a *Actor) {
			if a.Choose("loop", 2) == 1 {
				for range 2 {
					a.Step("tick")
				}
			}
		})
		r.State = func(*State) {}
	}
	_, err := searchPaths(t, setup, Options{Audit: true})
	f, ok := search.Find[*Failure](err)
	if !ok || f.Run != 2 || f.Reproducer() == nil || !strings.Contains(err.Error(), "inconsistent successor") {
		t.Fatal(err)
	}
	_, again := searchPaths(t, setup, Options{Audit: true, Schedule: Schedule(f.Reproducer())})
	if again == nil || !strings.Contains(again.Error(), "inconsistent successor") {
		t.Fatal(again)
	}

}

// TestExact checks the cost and coverage counters for exact snapshots of two
// increments.
func TestExact(t *testing.T) {
	var p Profile
	st := Search(t, func(r *Scheduler) {
		var f Fragment
		var count int
		for range 2 {
			r.Go(func(a *Actor) {
				if a.Step("add") {
					count++
					f.Invalidate()
				}
			})
		}
		r.State = func(s *State) { f.Append(s, func(s *State) { s.Int(count) }) }
		r.Check = func() error { return nil }
	}, Options{Exact: true, Profile: &p})
	if !st.Complete || st.States != 3 || p.Snapshots != 4 || p.Checks != 4 || p.Replayed != 0 || p.Setups != 2 || p.Bytes == 0 {
		t.Fatal(st, p)
	}
}

// BenchmarkNativeActors measures registration of five native actors.
func BenchmarkNativeActors(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		var r Scheduler
		for range 5 {
			r.Go(func(*Actor) {})
		}
	}
}

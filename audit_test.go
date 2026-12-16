package schedtest

import (
	"strings"
	"testing"
)

// TestAuditEncoder detects an omitted local when identical gates lead to
// different results.
func TestAuditEncoder(t *testing.T) {
	// Two paths reach the same gates, but the omitted local changes the next result.
	_, err := search(t, func(r *Run) {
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
}

// TestExact checks the cost and coverage counters for exact snapshots of two
// increments.
func TestExact(t *testing.T) {
	var p Profile
	st := Search(t, func(r *Run) {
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
		var r Run
		for range 5 {
			r.Go(func(*Actor) {})
		}
	}
}

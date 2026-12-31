package search

import (
	"strings"
	"testing"
)

// TestMinimizeSwitches checks that rearranging a failing schedule can reduce
// actor switches without deleting steps.
func TestMinimizeSwitches(t *testing.T) {
	f := Failure{Cause: Fault("failed"), Path: []Choice{{Actor: 0}, {Actor: 1}, {Actor: 0}, {Actor: 1}}}
	f.minimize(func(p []Choice) *Failure {
		if len(p) < 4 {
			return nil
		}
		return &Failure{Path: p, Cause: f.Cause}
	})
	if Schedule(f.Shorter) != "0,0,1,1" || !strings.Contains(f.Error(), "3 to 1 actor switches") {
		t.Fatal(&f)
	}
}

// A repeated actor after a clock advance cannot move before that clock.
func TestMinimizeSwitchesClock(t *testing.T) {
	f := Failure{Cause: Fault("failed"), Path: []Choice{{Actor: 0}, {Actor: 1}, {Actor: -1}, {Actor: 0}, {Actor: 1}, {Actor: 0}}}
	f.minimize(func(p []Choice) *Failure {
		if len(p) < len(f.Path) {
			return nil
		}
		if p[2].Actor != -1 {
			t.Fatal("moved across clock", p)
		}
		return &Failure{Path: p, Cause: f.Cause}
	})
	if Schedule(f.Shorter) != "0,1,@0s,0,0,1" {
		t.Fatal(f.Shorter)
	}
}
func BenchmarkMinimizeDistinct(b *testing.B) {
	path := make([]Choice, 8192)
	for i := range path {
		path[i].Actor = i
	}
	for b.Loop() {
		f := Failure{Cause: Fault("failed"), Path: path}
		f.minimize(func([]Choice) *Failure { return nil })
	}
}

package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestLaneCachedOutsider checks that a cached step of another actor updates the
// keys of the lanes that read the word it wrote. Two of three workers share a
// tally, and the writer has every distance to the group. The general search
// computes each key anew.
func TestLaneCachedOutsider(t *testing.T) {
	for before := range 4 {
		m, err := schedtest.CompileCase(before, func(s *schedtest.Scenario, before int) {
			slots := make([]int, 3)
			pair, single := new(laneTally), new(laneTally)
			for range before {
				s.Go("writer", func(a *schedtest.Actor) {
					for range 2 {
						pair.v ^= 1
						a.Step("write")
					}
				})
			}
			for id := range worker(3) {
				own := pair
				if id == 2 {
					own = single
				}
				s.Go("worker", func(a *schedtest.Actor) {
					for range 2 {
						slots[id] += 1 + own.v
						a.Step("work")
					}
				})
			}
			schedtest.Lanes(s, before, slots)
		})
		if err != nil {
			t.Fatal(err)
		}
		// Wrapping a callback forces the general search with persistent IDs.
		snapshots, check := m, m.Check
		snapshots.Check = func(s schedtest.ModelState) error { return check(s) }
		want := snapshots.Search(t, schedtest.Options{Symmetry: true})
		if got := m.Search(t, schedtest.Options{Symmetry: true}); got != want {
			t.Errorf("%d actors before the group: %v, want %v", before, got, want)
		}
	}
}

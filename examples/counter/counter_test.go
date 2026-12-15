package counter

import (
	"reflect"
	"testing"

	"github.com/loov/schedtest"
)

func TestGeneratedCaller(t *testing.T) {
	var outcomes [2]bool
	stats := schedtest.Search(t, schedtest.Options{}, func(r *schedtest.Run) {
		var w Counter
		r.Go(func(a *schedtest.Actor) {
			var f pickFrame
			f.Run(a, &w)
			if f.PC < 0 {
				outcomes[w.Count] = true
			}
		})
		r.State = func(s *schedtest.State) { s.Add("counter", w) }
	})
	if stats.Steps != 4 || !outcomes[0] || !outcomes[1] {
		t.Fatal(stats, outcomes)
	}
}

func TestResume(t *testing.T) {
	var f pickFrame
	var w Counter
	if label, n := f.Offer(); label != "reserve" || n != 2 {
		t.Fatal(label, n)
	}
	f.Resume(&w, 1)
	if label, n := f.Offer(); label != "pause" || n != 1 {
		t.Fatal(label, n)
	}
	if w.Count != 0 {
		t.Fatal("ran past pause")
	}
	clone := f
	clone.Resume(&w, 0)
	if w.Count != 1 || f.PC == clone.PC {
		t.Fatal(w, f, clone)
	}
}

type state struct {
	world  Counter
	actors [2]incrementFrame
}

func counterMachine() schedtest.Machine[state] {
	return schedtest.Machine[state]{
		Actors: 2,
		Offer:  func(s state, i int) (string, int) { return s.actors[i].Offer() },
		Resume: func(s state, c schedtest.Choice) state {
			s.actors[c.Actor].Resume(&s.world, c.Variant)
			return s
		},
	}
}

func TestBothSearches(t *testing.T) {
	var paths, resumed [][]schedtest.Choice
	var outcomes [3]bool
	replay := schedtest.Search(t, schedtest.Options{Trace: func(p []schedtest.Choice) { paths = append(paths, p) }}, func(r *schedtest.Run) {
		var s state
		for i := range s.actors {
			r.Go(func(a *schedtest.Actor) { s.actors[i].Run(a, &s.world) })
		}
		r.State = func(h *schedtest.State) { h.Add("counter", s.world) }
	})
	machine := counterMachine()
	machine.Check = func(s state) error {
		if s.world.Writes == 2 {
			outcomes[s.world.Count] = true
		}
		return nil
	}
	copied := machine.Search(t, schedtest.Options{Trace: func(p []schedtest.Choice) { resumed = append(resumed, p) }})
	t.Logf("replay %+v, resume %+v", replay, copied)
	if !reflect.DeepEqual(paths, resumed) || replay.States != copied.States || copied.Steps >= replay.Steps || !outcomes[1] || !outcomes[2] {
		t.Fatal(paths, resumed, outcomes)
	}
}

func BenchmarkResume(b *testing.B) {
	m := counterMachine()
	b.ReportAllocs()
	for b.Loop() {
		m.Search(b, schedtest.Options{})
	}
}

// Run the original functions without pruning so every schedule contributes
// to the comparison.
func TestNativeEquivalence(t *testing.T) {
	type observation struct {
		Path   []schedtest.Choice
		Values []Counter
	}
	explore := func(generated bool) []observation {
		var observations []observation
		var values []Counter
		schedtest.Search(t, schedtest.Options{Trace: func(path []schedtest.Choice) {
			observations = append(observations, observation{path, values})
		}}, func(r *schedtest.Run) {
			values = nil
			w := new(Counter)
			if generated {
				r.Go(func(a *schedtest.Actor) { new(pickFrame).Run(a, w) })
				r.Go(func(a *schedtest.Actor) { new(incrementFrame).Run(a, w) })
			} else {
				r.Go(func(a *schedtest.Actor) { Pick(a, w) })
				r.Go(func(a *schedtest.Actor) { Increment(a, w) })
			}
			r.Check = func() error { values = append(values, *w); return nil }
		})
		return observations
	}
	want, got := explore(false), explore(true)
	if len(want) != 20 || !reflect.DeepEqual(got, want) {
		t.Fatalf("native %v, generated %v", want, got)
	}
}

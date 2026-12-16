package counter

import (
	"reflect"
	"testing"

	"github.com/loov/schedtest"
)

func TestGeneratedCaller(t *testing.T) {
	var outcomes [2]bool
	stats := schedtest.Search(t, schedtest.Options{}, func(r *schedtest.Run) {
		var w Stock
		r.Go(func(a *schedtest.Actor) {
			var f recountFrame
			f.Run(a, &w)
			if f.PC < 0 {
				outcomes[w.OnHand] = true
			}
		})
		r.State = func(s *schedtest.State) { s.Add("stock", w) }
	})
	if stats.Steps != 4 || !outcomes[0] || !outcomes[1] {
		t.Fatal(stats, outcomes)
	}
}

func TestResume(t *testing.T) {
	var f recountFrame
	var w Stock
	if label, n := f.Offer(); label != "count" || n != 2 {
		t.Fatal(label, n)
	}
	f.Resume(&w, 1)
	if label, n := f.Offer(); label != "inspect" || n != 1 {
		t.Fatal(label, n)
	}
	if w.OnHand != 0 {
		t.Fatal("ran past inspect")
	}
	clone := f
	clone.Resume(&w, 0)
	if w.OnHand != 1 || f.PC == clone.PC {
		t.Fatal(w, f, clone)
	}
}

type state struct {
	world  Stock
	actors [2]returnItemFrame
}

func stockMachine() schedtest.Machine[state] {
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
		r.State = func(h *schedtest.State) { h.Add("stock", s.world) }
	})
	machine := stockMachine()
	machine.Check = func(s state) error {
		if s.world.Returns == 2 {
			outcomes[s.world.OnHand] = true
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
	m := stockMachine()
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
		Values []Stock
	}
	explore := func(generated bool) []observation {
		var observations []observation
		var values []Stock
		schedtest.Search(t, schedtest.Options{Trace: func(path []schedtest.Choice) {
			observations = append(observations, observation{path, values})
		}}, func(r *schedtest.Run) {
			values = nil
			w := new(Stock)
			if generated {
				r.Go(func(a *schedtest.Actor) { new(recountFrame).Run(a, w) })
				r.Go(func(a *schedtest.Actor) { new(returnItemFrame).Run(a, w) })
			} else {
				r.Go(func(a *schedtest.Actor) { Recount(a, w) })
				r.Go(func(a *schedtest.Actor) { ReturnItem(a, w) })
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

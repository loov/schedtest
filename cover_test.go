package schedtest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

func coverExample(s *Scenario) {
	var n int
	s.Cover("initial", func() bool { return n == 0 })
	s.Cover("one", func() bool { return n == 1 })
	s.Cover("two", func() bool { return n == 2 })
	s.Go("unrelated", func(a *Actor) { a.Step("extra") })
	s.Go("choose", func(a *Actor) { n = 1 + a.Choose("pick", 2) })
}

func TestCover(t *testing.T) {
	m, err := Compile(coverExample)
	if err != nil {
		t.Fatal(err)
	}
	var hits []Witness
	record := func(w Witness) { hits = append(hits, w) }
	for _, opts := range []Options{{}, {Seed: 5, Coverage: true}, {Auto: true}, {Reduction: ReductionPartialOrder}, {Reduction: ReductionDynamicOrder}, {Reduction: ReductionDPOR}, {Reduction: ReductionEntry}, {Reduction: ReductionPartialOrder, Verify: true}} {
		hits = nil
		opts.OnCover = record
		if _, err := m.Explore(opts); err != nil || len(hits) != 3 {
			t.Fatalf("%v %v", hits, err)
		}
		for _, w := range hits {
			if len(w.Path) > 0 && len(w.Reduced) > 0 && &w.Path[0] == &w.Reduced[0] {
				t.Fatal("independent witness paths share storage")
			}
			var found bool
			_, err := m.Explore(Options{Schedule: search.Schedule(w.Reduced), OnCover: func(v Witness) { found = found || w.Name == v.Name }})
			if err != nil || !found || len(w.Reduced) > len(w.Path) || search.Schedule(w.Reduced) == "" {
				t.Fatalf("%+v %v", w, err)
			}
		}
	}
	if _, err := m.Explore(Options{MaxRuns: 1}); err == nil || !strings.Contains(err.Error(), "unreached") {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{Workers: 2}); err == nil {
		t.Fatal("parallel coverage")
	}
}

func TestCheckpointCover(t *testing.T) {
	m, err := Compile(coverExample)
	if err != nil {
		t.Fatal(err)
	}
	cp := &Checkpoint{ID: "goals"}
	var got []Witness
	for i := 0; !cp.Done(); i++ {
		if i > 20 {
			t.Fatal("checkpoint stalled")
		}
		_, err = m.Explore(Options{Checkpoint: cp, MaxRuns: 1, OnCover: func(w Witness) { got = append(got, w) }})
		if err != nil {
			t.Fatal(err)
		}
		if !cp.Done() && len(got) > 0 {
			t.Fatal("reported incomplete coverage")
		}
		b, err := cp.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		cp = &Checkpoint{ID: "goals"}
		if err := cp.UnmarshalBinary(b); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 3 {
		t.Fatal(got)
	}
	for _, w := range got {
		// An empty schedule means a full search, not a zero-step replay.
		if search.Schedule(w.Path) == "" || search.Schedule(w.Reduced) == "" {
			t.Fatalf("witness %q lost its path: %#v", w.Name, w)
		}
		hit := false
		_, err = m.Explore(Options{Schedule: search.Schedule(w.Path), OnCover: func(other Witness) { hit = hit || other.Name == w.Name }})
		if err != nil || !hit {
			t.Fatal(w, err)
		}
	}
	// Reusing the checkpoint with a different set of goals must fail,
	// even after the original search has finished.
	testBindings(&m).Goals[0] = search.NewGoal("changed", func(ModelState) bool { return true })
	if _, err := m.Explore(Options{Checkpoint: cp}); err == nil {
		t.Fatal("accepted changed goals")
	}
}

// TestCheckpointCoverConcurrent checks that concurrent searches on one
// checkpoint get the in-use error instead of racing on its coverage. Run
// it with -race.
func TestCheckpointCoverConcurrent(t *testing.T) {
	m, err := Compile(coverExample)
	if err != nil {
		t.Fatal(err)
	}
	cp := &Checkpoint{ID: "goals"}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				_, err := m.Explore(Options{Checkpoint: cp, MaxRuns: 1})
				if err != nil && !strings.Contains(err.Error(), "in use") {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestCheckpointFailedCoverage(t *testing.T) {
	m, err := Compile(coverExample)
	if err != nil {
		t.Fatal(err)
	}
	for _, hold := range []func(ModelState) bool{func(ModelState) bool { panic("goal") }, func(ModelState) bool { return false }} {
		cp := &Checkpoint{ID: "failed"}
		testBindings(&m).Goals = []search.Goal[ModelState]{search.NewGoal("never", hold)}
		if _, err := m.Explore(Options{Checkpoint: cp}); err == nil {
			t.Fatal("missing failure")
		}
		if _, err := cp.MarshalBinary(); err == nil || cp.Done() {
			t.Error("saved failed checkpoint", err, cp.Done())
		}
		if _, err := m.Explore(Options{Checkpoint: cp}); err == nil || !strings.Contains(err.Error(), "failed checkpoint") {
			t.Error("resumed failed checkpoint", err)
		}
	}
}

// A response can require steps both before and after the goal. The
// witness returned by OnCover must pass the same replay as its input.
func TestCoverStutter(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var good, reached bool
		s.Go("ready", func(*Actor) { good = true })
		s.Go("hit", func(*Actor) { reached = true })
		s.Cover("hit", func() bool { return reached })
		s.LeadsTo("ready", func() bool { return reached }, func() bool { return good })
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"0,1", "1,0"} {
		var hit Witness
		o := Options{Stutter: true, Schedule: path, OnCover: func(w Witness) { hit = w }}
		if _, err := m.Explore(o); err != nil || hit.Name != "hit" {
			t.Fatal(hit, err)
		}
		for _, p := range [][]Choice{hit.Path, hit.Reduced} {
			found := false
			o.Schedule = search.Schedule(p)
			o.OnCover = func(Witness) { found = true }
			if _, err := m.Explore(o); err != nil || !found {
				t.Errorf("%s became %s, covered %t, err %v", path, o.Schedule, found, err)
			}
		}
	}
}

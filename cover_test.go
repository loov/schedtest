package schedtest

import (
	"strings"
	"testing"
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
	for _, opts := range []Options{{}, {Seed: 5, Coverage: true}, {Auto: true}} {
		hits = nil
		opts.OnCover = record
		if _, err := m.Explore(opts); err != nil || len(hits) != 3 {
			t.Fatalf("%v %v", hits, err)
		}
		for _, w := range hits {
			var found bool
			_, err := m.Explore(Options{Schedule: Schedule(w.Reduced), OnCover: func(v Witness) { found = found || w.Name == v.Name }})
			if err != nil || !found || len(w.Reduced) > len(w.Path) || Schedule(w.Reduced) == "" {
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

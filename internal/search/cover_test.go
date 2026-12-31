package search

import (
	"fmt"
	"strings"
	"testing"
)

func TestModelOnly(t *testing.T) {
	s := new(Scenario)
	for name, call := range map[string]func(){
		"Cover":   func() { s.Cover("goal", nil) },
		"LeadsTo": func() { s.LeadsTo("response", nil, nil) },
		"Can":     func() { s.Can(nil) },
		"Waiters": func() { s.Waiters(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if got := fmt.Sprint(recover()); got != "schedtest: "+name+" requires a compiled model" {
					t.Fatalf("unexpected panic: %v", got)
				}
			}()
			call()
		})
	}
}

// DPOR can run the left writer first and skip the only state where
// the right writer has started alone.
func TestCoverageAfterReduction(t *testing.T) {
	m := twoWriters()
	m.Access = func(s [2]int, i int) Access { return Access{Write: 1 << i} }
	var hits []Witness
	o := Options{Reduction: ReductionDPOR, OnCover: func(w Witness) { hits = append(hits, w) }}
	m.bind.Goals = []Goal[[2]int]{{"left", func(s [2]int) bool { return s[0] > 0 }}}
	quick, err := m.Explore(o)
	if err != nil || len(hits) != 1 {
		t.Fatal(quick, hits, err)
	}
	hits = nil
	m.bind.Goals = append(m.bind.Goals, Goal[[2]int]{"right alone", func(s [2]int) bool { return s[0] == 0 && s[1] > 0 }})
	full, err := m.Explore(o)
	if err != nil || len(hits) != 2 || full.Steps <= quick.Steps {
		t.Fatal(quick, full, hits, err)
	}
	for _, hit := range hits {
		var s [2]int
		for _, c := range hit.Path {
			s = m.Resume(s, c)
		}
		if hit.Name == "right alone" && s != [2]int{0, 1} {
			t.Fatal(hit)
		}
	}
	m.bind.Goals[1].holds = func([2]int) bool { return false }
	if _, err := m.Explore(o); err == nil || !strings.Contains(err.Error(), "right alone") {
		t.Fatal(err)
	}
}

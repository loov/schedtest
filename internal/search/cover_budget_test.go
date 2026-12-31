package search

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// skippingMachine has three independent writers. An order reduction runs them
// in one order and skips most of the states between.
func skippingMachine(names ...string) (Machine[[3]int], *int64) {
	used := new(int64)
	m := Machine[[3]int]{Actors: 3,
		Offer:  func(s [3]int, i int) (string, int) { return "write", 1 - s[i] },
		Resume: func(s [3]int, c Choice) [3]int { *used++; s[c.Actor]++; return s },
		Access: func(_ [3]int, i int) Access { return Access{Write: 1 << i} },

		StorageBytes: func() int64 { return *used },
	}
	for _, g := range []Goal[[3]int]{
		{"first", func(s [3]int) bool { return s == [3]int{1, 0, 0} }},
		{"last alone", func(s [3]int) bool { return s == [3]int{0, 0, 1} }},
		{"impossible", func(s [3]int) bool { return s[0] > 1 }},
	} {
		if slices.Contains(names, g.name) {
			m.bind.Goals = append(m.bind.Goals, g)
		}
	}
	return m, used
}

// TestCoverageBudgetRetry checks that a budget with room left does not turn a
// goal that the reduction skipped into a missed one.
func TestCoverageBudgetRetry(t *testing.T) {
	for _, reduction := range []Reduction{ReductionPartialOrder, ReductionDynamicOrder, ReductionDPOR} {
		for name, budget := range map[string]Options{
			"none":      {},
			"TimeLimit": {TimeLimit: time.Hour},
			"MaxRuns":   {MaxRuns: 1000},
			"MaxBytes":  {MaxBytes: 1000},
			"all":       {TimeLimit: time.Hour, MaxRuns: 1000, MaxBytes: 1000},
		} {
			where := fmt.Sprintf("reduction %d, %s", reduction, name)
			budget.Reduction = reduction
			m, _ := skippingMachine("first", "last alone")
			var hits []string
			budget.OnCover = func(w Witness) {
				hits = append(hits, w.Name)
				if len(w.Path) != 1 {
					t.Errorf("%s: %s has the path %v", where, w.Name, w.Path)
				}
			}
			st, err := m.Explore(budget)
			slices.Sort(hits)
			if err != nil || !st.Complete || !slices.Equal(hits, []string{"first", "last alone"}) {
				t.Errorf("%s: %+v, %v, hits %q", where, st, err, hits)
			}
			// A complete search without the reduction proves the miss.
			m, _ = skippingMachine("first", "impossible")
			budget.OnCover = nil
			st, err = m.Explore(budget)
			if missed, ok := err.(missedGoals); !ok || st.Complete || !slices.Equal(missed, []string{"impossible"}) { //nolint:errorlint // An incomplete search wraps the goals.
				t.Errorf("%s: %+v, %v", where, st, err)
			}
		}
	}
}

// TestCoverageRetryLimit tries every budget up to one that is large enough. The
// search and its retry together must keep to it, and a retry that the budget
// cuts says so.
func TestCoverageRetryLimit(t *testing.T) {
	for _, reduction := range []Reduction{ReductionPartialOrder, ReductionDynamicOrder, ReductionDPOR} {
		m, _ := skippingMachine("first")
		quick, err := m.Explore(Options{Reduction: reduction})
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"runs", "bytes"} {
			passed := false
			for limit := 1; limit <= 40; limit++ {
				m, used := skippingMachine("first", "last alone")
				o := Options{Reduction: reduction}
				if kind == "runs" {
					o.MaxRuns = limit
				} else {
					o.MaxBytes = int64(limit)
				}
				traced := 0
				o.Trace = func([]Choice) { traced++ }
				st, err := m.Explore(o)
				where := fmt.Sprintf("reduction %d, %d %s: %+v, %v", reduction, limit, kind, st, err)
				// A search that a budget cut can pass, but not as complete.
				if st.Complete && (err != nil || st.States != 7) {
					t.Error(where)
				}
				if kind == "runs" && (st.Runs > limit || st.Runs != traced) {
					t.Errorf("%s: %d paths", where, traced)
				}
				// The search stops after the step that exceeds the limit.
				if kind == "bytes" && (*used > int64(limit)+1 || *used > int64(limit) && !errors.Is(err, ErrStorageLimit)) {
					t.Errorf("%s: %d bytes", where, *used)
				}
				if err != nil && !errors.Is(err, ErrStorageLimit) {
					if !Has[IncompleteCoverage](err) {
						t.Errorf("%s: not marked as incomplete", where)
					}
					// The retry must not lose the goal that the first search met.
					if limit >= quick.Runs && strings.Contains(err.Error(), "first") {
						t.Errorf("%s: lost a witness", where)
					}
					// The others visit every state here.
					if kind == "runs" && reduction == ReductionDPOR && limit == quick.Runs && !strings.Contains(err.Error(), "reduction") {
						t.Errorf("%s: does not name the reduction", where)
					}
				}
				if passed && err != nil {
					t.Errorf("%s: a smaller budget was enough", where)
				}
				passed = err == nil
			}
			if !passed {
				t.Errorf("reduction %d: no budget of %s was enough", reduction, kind)
			}
		}
	}
}

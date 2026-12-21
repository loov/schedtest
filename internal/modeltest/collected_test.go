package modeltest

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// churn allocates more in total than the model allows at once, then blocks.
func churn(s *schedtest.Scenario) {
	sum := 0
	s.Go("worker", func(a *schedtest.Actor) {
		for i := range 6 {
			buf := make([]int, 200_000)
			buf[i] = 1
			sum += buf[i]
			a.Step("next")
		}
		var mu sync.Mutex
		mu.Lock()
		mu.Lock()
	})
}

// TestHistoryKeepsGarbage checks that a failure report still explains a
// deadlock when the search had to collect garbage to reach it.
func TestHistoryKeepsGarbage(t *testing.T) {
	m, err := schedtest.Compile(churn)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.WaitFor) != 1 || f.WaitFor[0].Operation != "Mutex.Lock" || f.WaitFor[0].AcquiredBy != 0 {
		t.Fatal(err)
	}
	if len(f.Events) == 0 || len(f.Events[len(f.Events)-1].Sync) == 0 {
		t.Fatal("no synchronization in the last step")
	}
}

// TestMovedChange checks that a trace does not report a variable as written
// when the collector only moved the object it points to.
func TestMovedChange(t *testing.T) {
	type pair struct {
		y    *int
		list []int
		box  any
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var x *int
		var p pair
		s.Go("worker", func(a *schedtest.Actor) {
			x = new(int)
			n := new(int)
			p = pair{n, make([]int, 2), n}
			a.Step("drop")
			x = nil
			a.Step("grow")
			p.list = append(p.list, 1)
			a.Step("fail")
			if x == nil {
				panic("stop")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Events) != 4 {
		t.Fatal(err)
	}
	names := func(e schedtest.Event) string {
		var out []string
		for _, c := range e.Changes {
			out = append(out, c.Field)
		}
		return strings.Join(out, " ")
	}
	if got := names(f.Events[1]); got != "x" {
		t.Errorf("dropping x changed %q", got)
	}
	if got := names(f.Events[2]); got != "p.list" {
		t.Errorf("append changed %q", got)
	}
}

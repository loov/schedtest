package modeltest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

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

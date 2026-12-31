package caseinput

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type labelInput struct {
	Name string
	N    int
}

func namedActors(s *schedtest.Scenario, x *labelInput) {
	s.Go("fixed", func(a *schedtest.Actor) {})
	s.Go(x.Name, func(a *schedtest.Actor) { a.Step("pause") })
	s.Group(x.Name, x.N, func(a *schedtest.Actor) {})
}

func TestCaseLabels(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		build := func(x *labelInput) schedtest.Compiled {
			m, err := schedtest.CompileCase(x, namedActors)
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		x := &labelInput{"alpha", 2}
		first := build(x)
		*x = labelInput{"", 1}
		second := build(x)
		check := func(m schedtest.Compiled, names ...string) {
			if m.Actors != len(names) {
				t.Fatal(m.Actors, names)
			}
			var script schedtest.Script
			for i, name := range names {
				got, n := m.Offer(m.Initial, i)
				// Managed frames start with the filename. A typed
				// snapshot prefixes the location with the actor name.
				site := strings.TrimPrefix(m.Site(m.Initial, i), name+" ./")
				if got != name || n != 1 || !strings.HasPrefix(site, "labels_test.go:") {
					t.Fatal(i, got, n, m.Site(m.Initial, i))
				}
				script.Run(name)
			}
			if got := script.Check(t, m); len(got) != len(names)+1 {
				t.Fatal(got)
			}
			for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
				if stats, err := m.Explore(opts); err != nil || !stats.Complete {
					t.Fatal(opts, stats, err)
				}
			}
		}
		check(first, "fixed", "alpha", "alpha[0]", "alpha[1]")
		check(second, "fixed", "actor1", "[0]")
	})
}

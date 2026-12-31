package boundary

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestRuntimeChoices(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			n := 2
			s.Go("choose", func(a *schedtest.Actor) { a.Choose("pick", n) })
			s.Go("change", func(a *schedtest.Actor) { n = 3 })
		})
		if err != nil {
			t.Fatal(err)
		}
		// Choose evaluates its argument before suspending the actor.
		first := m.Resume(m.Initial, schedtest.Choice{Actor: 0})
		second := m.Resume(m.Initial, schedtest.Choice{Actor: 1})
		for i, state := range []schedtest.ModelState{
			m.Resume(first, schedtest.Choice{Actor: 1}),
			m.Resume(second, schedtest.Choice{Actor: 0}),
		} {
			want := 2 + i
			if label, n := m.Offer(state, 0); label != "pick" || n != want {
				t.Fatal(label, n, want)
			}
		}
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
			stats := schedtest.Check(t, func(s *schedtest.Scenario) {
				s.Go("nested", func(a *schedtest.Actor) {
					n := a.Choose("size", 3) + 1
					if a.Choose("index", n) >= n {
						panic("bad index")
					}
				})
			}, opts)
			if !stats.Complete || stats.Runs != 6 {
				t.Fatal(stats)
			}
		}
		bad, err := schedtest.Compile(func(s *schedtest.Scenario) {
			s.Go("bad", func(a *schedtest.Actor) { a.Choose("bad", a.Choose("size", 2)) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = bad.Explore(schedtest.Options{})
		if f, ok := errors.AsType[*schedtest.Failure](err); !ok || f.Matches(f) || !strings.Contains(err.Error(), "invalid choice count") {
			t.Fatal("invalid choice count should report misuse", err)
		}
	})
}

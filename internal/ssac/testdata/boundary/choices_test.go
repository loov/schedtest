package boundary

import (
	"errors"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func TestRuntimeChoices(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(func(s *st.Scenario) {
			n := 2
			s.Go("choose", func(a *st.Actor) { a.Choose("pick", n) })
			s.Go("change", func(a *st.Actor) { n = 3 })
		})
		if err != nil {
			t.Fatal(err)
		}
		// Choose evaluates its argument before suspending the actor.
		first := m.Resume(m.Initial, st.Choice{Actor: 0})
		second := m.Resume(m.Initial, st.Choice{Actor: 1})
		for i, state := range []st.ModelState{
			m.Resume(first, st.Choice{Actor: 1}),
			m.Resume(second, st.Choice{Actor: 0}),
		} {
			want := 2 + i
			if label, n := m.Offer(state, 0); label != "pick" || n != want {
				t.Fatal(label, n, want)
			}
		}
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			stats := st.Check(t, func(s *st.Scenario) {
				s.Go("nested", func(a *st.Actor) {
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
		bad, err := st.Compile(func(s *st.Scenario) {
			s.Go("bad", func(a *st.Actor) { a.Choose("bad", a.Choose("size", 2)) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = bad.Explore(st.Options{})
		if f, ok := errors.AsType[*st.Failure](err); !ok || f.Matches(f) || !strings.Contains(err.Error(), "invalid choice count") {
			t.Fatal("invalid choice count should report misuse", err)
		}
	})
}

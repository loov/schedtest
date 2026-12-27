package boundary_test

import (
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

type helperInput struct {
	Width int
}

func registerProbe(s *st.Scenario, try func() bool, mu *sync.Mutex) {
	s.Go("try", func(a *st.Actor) {
		if try() {
			defer mu.Unlock()
			a.Step("held")
		}
	})
}

func TestCaseSetupMethod(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(func(s *st.Scenario) {
			var state struct{ mu sync.Mutex }
			registerProbe(s, state.mu.TryLock, &state.mu)
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []st.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
			got, err := m.Explore(opts)
			if err != nil || !got.Complete || got.Steps != 3 {
				t.Fatal(opts, got, err)
			}
		}
	})
}

func registerChoice(s *st.Scenario, p *helperInput, initial int) {
	s.Go("choose", func(a *st.Actor) {
		if p.Width != initial+1 {
			panic("stale registration")
		}
		a.Choose("pick", p.Width)
	})
}

func TestCaseSetupHelper(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, width := range []int{1, 4} {
			p := &helperInput{Width: width}
			m, err := st.CompileCase(p, func(s *st.Scenario, input *helperInput) {
				registerChoice(s, input, input.Width)
				input.Width++
			})
			if err != nil {
				t.Fatal(err)
			}
			p.Width = 99
			got, err := m.Explore(st.Options{Exhaustive: true})
			if err != nil || !got.Complete || got.Runs != width+1 {
				t.Fatal(width, got, err)
			}
		}
	})
}

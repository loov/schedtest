package boundary_test

import (
	"testing"

	st "github.com/loov/schedtest"
)

type helperInput struct {
	Width int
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

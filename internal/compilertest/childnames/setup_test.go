package childnames

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestChild(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		got := st.Check(t, func(s *st.Scenario) {
			s.Go("one", func(a *st.Actor) { a.Step("pause") })
		}, st.Options{})
		if !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
	})
}

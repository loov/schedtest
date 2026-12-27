package boundary_test

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestExternal(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		stats := st.Check(t, func(s *st.Scenario) {
			s.Go("external", func(a *st.Actor) {
				if a.Choose("delta", 2) > 1 {
					panic("bad choice")
				}
			})
		}, st.Options{})
		if !stats.Complete || stats.Runs != 2 {
			t.Fatal(stats)
		}
	})
}

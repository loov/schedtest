package boundary_test

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestExternal(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		stats := schedtest.Check(t, func(s *schedtest.Scenario) {
			s.Go("external", func(a *schedtest.Actor) {
				if a.Choose("delta", 2) > 1 {
					panic("bad choice")
				}
			})
		}, schedtest.Options{})
		if !stats.Complete || stats.Runs != 2 {
			t.Fatal(stats)
		}
	})
}

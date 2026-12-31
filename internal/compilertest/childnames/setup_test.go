package childnames

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestChild(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		got := schedtest.Check(t, func(s *schedtest.Scenario) {
			s.Go("one", func(a *schedtest.Actor) { a.Step("pause") })
		}, schedtest.Options{})
		if !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
	})
}

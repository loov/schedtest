package other

import (
	"testing"

	"github.com/loov/schedtest"
)

func Other(s *schedtest.Scenario) {
	s.Go("other", func(a *schedtest.Actor) { a.Step("start") })
}
func TestCompiledSetup(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) { schedtest.Check(t, Other, schedtest.Options{}) })
}

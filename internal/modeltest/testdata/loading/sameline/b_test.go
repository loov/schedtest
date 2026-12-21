package sameline

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestSameLine(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {})
	}, schedtest.Options{})
}

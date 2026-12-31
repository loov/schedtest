//go:build boundarytag

package boundary_test

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestTagged(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, func(s *schedtest.Scenario) { s.Go("tagged", func(a *schedtest.Actor) { a.Step("yield") }) }, schedtest.Options{})
	})
}

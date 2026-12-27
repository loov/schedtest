//go:build boundarytag

package boundary_test

import (
	st "github.com/loov/schedtest"
	"testing"
)

func TestTagged(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		st.Check(t, func(s *st.Scenario) { s.Go("tagged", func(a *st.Actor) { a.Step("yield") }) }, st.Options{})
	})
}

package other

import (
	"testing"

	st "github.com/loov/schedtest"
)

func Other(s *st.Scenario) {
	s.Go("other", func(a *st.Actor) { a.Step("start") })
}
func TestCompiledSetup(t *testing.T) {
	st.Run(t, func(t *testing.T) { st.Check(t, Other, st.Options{}) })
}

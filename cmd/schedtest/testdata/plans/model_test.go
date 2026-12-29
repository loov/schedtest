package plans

import (
	st "github.com/loov/schedtest"
	"testing"
)

//schedtest:scenario
func Set(s *st.Scenario) {
	s.Go("set", func(a *st.Actor) { a.Step("start") })
}
func newSet() {}
func TestSet(t *testing.T) {
	st.Run(t, func(t *testing.T) { st.Check(t, Set, st.Options{}) })
}

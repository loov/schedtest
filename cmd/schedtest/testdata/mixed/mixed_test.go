package mixed

import (
	"testing"

	"github.com/loov/schedtest/native"

	st "github.com/loov/schedtest"
)

func Set(s *st.Scenario) {
	var x int
	s.Go("set", func(a *st.Actor) { x = 1 })
	s.Invariant(func() bool { return x == 0 })
}
func TestNative(t *testing.T) { native.Check(t, Set, st.Options{}) }
func TestCompiledSetup(t *testing.T) {
	st.Run(t, func(t *testing.T) { st.Check(t, Set, st.Options{}) })
}

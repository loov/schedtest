package mixed

import (
	"testing"

	"github.com/loov/schedtest/native"

	"github.com/loov/schedtest"
)

func Set(s *schedtest.Scenario) {
	var x int
	s.Go("set", func(a *schedtest.Actor) { x = 1 })
	s.Invariant(func() bool { return x == 0 })
}
func TestNative(t *testing.T) { native.Check(t, Set, schedtest.Options{}) }
func TestCompiledSetup(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) { schedtest.Check(t, Set, schedtest.Options{}) })
}

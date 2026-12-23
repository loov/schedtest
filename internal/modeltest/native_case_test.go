package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestNativeCaseCopy(t *testing.T) {
	x := 1
	m, err := schedtest.CompileCase(&x, func(s *schedtest.Scenario, n *int) {
		s.Go("actor", func(a *schedtest.Actor) {
			if *n == 1 {
				a.Fatal("one")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	x = 2
	_, failure := m.Explore(schedtest.Options{})
	replay, err := m.ReplayNative(t, failure)
	if err != nil || !replay.Reproduced {
		t.Fatal(failure, replay.Native, err)
	}
}

package loopvar

import (
	"testing"

	"github.com/loov/schedtest"
	"golang.org/x/sync/semaphore"
)

func TestDependency(t *testing.T) {
	if semaphore.First() != 2 {
		t.Fatal("expected a shared loop variable")
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
			if semaphore.First() != 2 {
				panic("dependency used per-iteration variables")
			}
		})
	}, schedtest.Options{})
}

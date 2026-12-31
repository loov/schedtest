package caseinput

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

// A pointer phi may carry nil even when the only address is a known cell.
// A recovering caller must leave the Once completed for other workers.
func onceNilStore(s *schedtest.Scenario) {
	var once sync.Once
	var x int
	enabled := false
	s.Group("worker", 2, func(*schedtest.Actor) {
		defer func() { recover() }()
		once.Do(func() {
			var p *int
			if enabled {
				p = &x
			}
			*p = 1
		})
	})
}

func onceNilLoad(s *schedtest.Scenario) {
	var once sync.Once
	var x int
	enabled := false
	s.Group("worker", 2, func(*schedtest.Actor) {
		defer func() { recover() }()
		once.Do(func() {
			var p *int
			if enabled {
				p = &x
			}
			x = *p
		})
	})
}

func TestOnceRecovery(t *testing.T) {
	for _, setup := range []fixturetest.Setup{onceNilStore, onceNilLoad} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{}); err != nil || !got.Complete {
			t.Error(got, err)
		}
	}
	fixturetest.RejectAtSource(t, onceNilStore, onceNilLoad)
}

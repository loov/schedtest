package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type lockMethods interface {
	Lock()
	Unlock()
}

func checkLocker(l sync.Locker) {
	if l == nil {
		panic("nil interface")
	}
	var x lockMethods = l
	var y sync.Locker = x
	m, ok := y.(*sync.Mutex)
	if !ok || m != nil || l != y || l != x || x != l || any(x) != any(l) {
		panic("lost dynamic type")
	}
}

func TestTypedNilLocker(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var p *sync.Mutex
			checkLocker(p)
			var x lockMethods = p
			checkLocker(x)
		})
	}, schedtest.Options{})
}

func TestLockerChange(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var l sync.Locker = &mu
		s.Go("", func(*schedtest.Actor) {
			var x lockMethods = l
			x.Lock()
			var y sync.Locker = x
			y.Unlock()
			if y != l || x != l || l != x || any(x) != any(l) {
				panic("lost lock identity")
			}
			var other lockMethods = new(sync.Mutex)
			if other == l || l == other {
				panic("equal distinct locks")
			}
		})
	}, schedtest.Options{})
}

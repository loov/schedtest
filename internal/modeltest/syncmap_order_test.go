package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestSyncMapReceiverBeforeKey(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("map", func(*schedtest.Actor) {
			var m *sync.Map
			key := []int{1}
			for _, op := range []func(){func() { m.Load(key) }, func() { m.Store(key, 1) }, func() { m.Delete(key) }, func() { m.CompareAndSwap(key, 1, 2) }} {
				if got := recoveredText(op); got != nilText {
					panic(got)
				}
				m = new(sync.Map)
				if got := runtimeFailure(op); got != "runtime error: hash of unhashable type []int" {
					panic(got)
				}
				m = nil
			}
		})
	})
}

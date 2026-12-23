package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func cloneCond[T any](c *T) *T {
	copyOf := make([]T, 1)
	copy(copyOf, []T{*c})
	return &copyOf[0]
}

func TestCondCopyAfterUse(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("copy", func(a *schedtest.Actor) {
			for i := range 2 {
				var l sync.Locker = &sync.Mutex{}
				if i == 1 {
					l = &sync.RWMutex{}
				}
				c := sync.NewCond(l)
				clone := cloneCond(c)
				c.Signal()
				clone.Broadcast()
				a.Step("copy used")
				c.Broadcast()
				clone.Signal()
				bad := cloneCond(c)
				a.Step("copied")
				panicProgram(a, "sync.Cond is copied", func() { bad.Signal() })
				panicProgram(a, "sync.Cond is copied", func() { bad.Broadcast() })
				panicProgram(a, "sync.Cond is copied", func() { bad.Wait() })
			}
		})
	})
}

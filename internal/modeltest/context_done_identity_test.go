package modeltest

import (
	"context"
	"testing"

	"github.com/loov/schedtest"
)

func TestContextDoneIdentity(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		first, cancel := context.WithCancel(context.Background())
		cancel()
		s.Go("", func(a *schedtest.Actor) {
			bg := context.Background()
			second, stop := context.WithCancel(bg)
			stop()
			a.Step("cancelled")
			shared := first.Done()
			if shared == nil || second.Done() != shared {
				panic("late Done")
			}
			<-shared
			early, end := context.WithCancel(bg)
			observed := context.WithValue(early, "key", 1).Done()
			end()
			if observed == shared || early.Done() != observed {
				panic("early Done")
			}
			<-observed
			parent, finish := context.WithCancel(bg)
			_, remove := context.WithCancel(parent)
			remove()
			finish()
			if parent.Done() == shared {
				panic("child missed parent Done")
			}
			callback, cancelCallback := context.WithCancel(bg)
			removeCallback := context.AfterFunc(callback, func() {})
			removeCallback()
			cancelCallback()
			if callback.Done() == shared {
				panic("callback missed parent Done")
			}
		})
	}, schedtest.Options{})
}

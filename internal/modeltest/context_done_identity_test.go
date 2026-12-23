package modeltest

import (
	"context"
	"strings"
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

func TestFirstDoneGap(t *testing.T) {
	for i := range 3 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, how int) {
			other, stop := context.WithCancel(context.Background())
			stop()
			closed := other.Done()
			ctx, cancel := context.WithCancel(context.Background())
			ready := make(chan struct{})
			s.Go("observe", func(*schedtest.Actor) {
				switch how {
				case 0:
					_ = ctx.Done()
				case 1:
					_, end := context.WithCancel(ctx)
					defer end()
				case 2:
					_, end := context.WithCancelCause(ctx)
					defer end(nil)
				}
				close(ready)
			})
			s.Go("cancel", func(a *schedtest.Actor) {
				cancel()
				if ctx.Done() != closed {
					select {
					case <-ready:
					default:
						a.Fatal("observed before ready")
					}
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "observed before ready") {
			t.Errorf("case %d: %v", i, err)
		}
	}
}

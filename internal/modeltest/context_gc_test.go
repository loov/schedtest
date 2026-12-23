package modeltest

import (
	"context"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestCollectTimersWithContext(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		ctx := context.Background()
		s.Go("timer", func(a *schedtest.Actor) {
			if a.Choose("create", 2) != 0 {
				if !time.NewTimer(time.Hour).Stop() {
					panic("timer already stopped")
				}
				if !context.AfterFunc(ctx, func() { panic("stopped") })() {
					panic("callback already stopped")
				}
			}
			a.Step("done")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	step := schedtest.Choice{Actor: 0}
	start := m.Resume(m.Initial, step)
	x := m.Resume(start, step)
	y := m.Resume(start, schedtest.Choice{Actor: 0, Variant: 1})
	for range 4 {
		if gate, _ := m.Offer(y, 0); gate == "done" {
			break
		}
		y = m.Resume(y, step)
	}
	if x != y {
		t.Fatalf("retained stopped timers: %v", m.Check(y))
	}
	m.Search(t, schedtest.Options{Verify: true})
}

func TestCollectContextStop(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		ctx, cancel := context.WithCancel(context.Background())
		s.Go("timer", func(a *schedtest.Actor) {
			defer cancel()
			tm := time.NewTimer(time.Hour)
			stop := context.AfterFunc(ctx, func() { panic("stopped callback") })
			defer stop()
			tm.Stop()
			a.Step("collect")
			other := context.AfterFunc(ctx, func() {})
			if !other() || other() {
				panic("stopped wrong callback")
			}
		})
	}, schedtest.Options{})
}

func TestCollectPendingContextCallback(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("timer", func(a *schedtest.Actor) {
			ctx, cancel := context.WithCancel(context.Background())
			fired := make(chan struct{})
			context.AfterFunc(ctx, func() { close(fired) })
			a.Step("collect")
			cancel()
			<-fired
		})
	}, schedtest.Options{})
}

func TestContextTail(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		parent, cancel := context.WithCancel(context.Background())
		s.Go("", func(a *schedtest.Actor) {
			ctx, stop := context.WithCancel(parent)
			stop()
			if ctx.Err() != context.Canceled {
				panic("live child")
			}
			child, release := context.WithCancel(parent)
			defer release()
			a.Step("relocate")
			expired, finish := context.WithTimeout(child, -1)
			defer finish()
			other, done := context.WithCancel(context.WithValue(child, "key", "value"))
			defer done()
			cancel()
			if expired.Err() != context.DeadlineExceeded || child.Err() != context.Canceled || other.Err() != context.Canceled {
				panic("lost context")
			}
			after, end := context.WithCancel(other)
			defer end()
			if after.Err() != context.Canceled {
				panic("missed cancellation")
			}
		})
	}, schedtest.Options{})
}

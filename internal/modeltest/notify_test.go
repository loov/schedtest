package modeltest

import (
	"context"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestCancelCallback(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			fired := make(chan struct{})
			stop := context.AfterFunc(ctx, func() { close(fired) })
			s.Go("", func(*schedtest.Actor) { cancel() })
			s.Go("", func(*schedtest.Actor) {
				if !stop() {
					<-fired
				}
				if stop() {
					panic("stopped twice")
				}
			})
		}, schedtest.Options{})
	}
}

func TestNotifyAfterCancel(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			done := make(chan int)
			stop := context.AfterFunc(ctx, func() { done <- 1 })
			defer stop()
			if stop() || <-done != 1 {
				panic("missed cancellation")
			}
		})
	}, schedtest.Options{})
}

func TestTimerChannels(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				tm := time.NewTimer(time.Second)
				defer tm.Stop()
				if cap(tm.C) != 0 || len(tm.C) != 0 || !tm.Stop() || tm.Stop() {
					panic("stop")
				}
				start := time.Now()
				tm.Reset(2 * time.Second)
				if (<-tm.C).Before(start.Add(2 * time.Second)) {
					panic("early delivery")
				}
				if tm.Stop() {
					panic("stale delivery")
				}
				tick := time.NewTicker(time.Second)
				defer tick.Stop()
				<-tick.C
				tick.Reset(time.Second)
				<-tick.C
				tick.Stop()
				<-time.After(time.Second)
			})
		}, schedtest.Options{})
	}
}

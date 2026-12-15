package model_test

import (
	"context"
	"github.com/loov/schedtest"
	"testing"
	"time"
)

func TestCancelCallback(t *testing.T) {
	for _, compare := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Compare: compare}
		cfg.Check(t, func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			fired := make(chan struct{})
			stop := context.AfterFunc(ctx, func() { close(fired) })
			s.Go(func() { cancel() })
			s.Go(func() {
				if !stop() {
					<-fired
				}
				if stop() {
					panic("stopped twice")
				}
			})
		})
	}
}

func TestNotifyAfterCancel(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go(func() {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			done := make(chan int)
			stop := context.AfterFunc(ctx, func() { done <- 1 })
			defer stop()
			if stop() || <-done != 1 {
				panic("missed cancellation")
			}
		})
	})
}

func TestTimerChannels(t *testing.T) {
	for _, compare := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Compare: compare}
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go(func() {
				tm := time.NewTimer(time.Second)
				defer tm.Stop()
				if cap(tm.C) != 0 || len(tm.C) != 0 || !tm.Stop() || tm.Stop() {
					panic("stop")
				}
				if tm.Reset(2 * time.Second) {
					panic("reset")
				}
				<-tm.C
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
		})
	}
}

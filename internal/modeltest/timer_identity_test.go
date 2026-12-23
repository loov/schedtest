package modeltest

import (
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func clearTimer[T any](p *T) { var zero T; *p = zero }

func TestTimerInitialization(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("timers", func(a *schedtest.Actor) {
			timer := time.NewTimer(time.Second)
			ch := timer.C
			alias := timer
			clearTimer(alias)
			a.Step("overwritten")
			panicProgram(a, "time: Stop called on uninitialized Timer", func() { timer.Stop() })
			panicProgram(a, "time: Reset called on uninitialized Timer", func() { timer.Reset(time.Second) })
			<-ch
			ticker := time.NewTicker(time.Second)
			ch = ticker.C
			clearTimer(ticker)
			ticker.Stop()
			panicProgram(a, "time: Reset called on uninitialized Ticker", func() { ticker.Reset(time.Second) })
			<-ch
		})
	}
	schedtest.Check(t, setup, schedtest.Options{})
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, setup, schedtest.Options{})
}

func TestTimerIdentity(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("timer", func(a *schedtest.Actor) {
			tm := time.NewTimer(time.Hour)
			tm.Stop()
			ticker := time.NewTicker(time.Hour)
			ticker.Stop()
			callback := time.AfterFunc(time.Hour, func() {})
			callback.Stop()
			saved := *callback
			a.Step("stopped")
			if saved != *callback || saved == (time.Timer{}) || *tm == (time.Timer{C: tm.C}) || *ticker == (time.Ticker{C: ticker.C}) {
				panic("lost initialization")
			}
		})
	})
}

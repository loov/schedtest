package modeltest

import (
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestTimerValueChannel(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var timer time.Timer
		s.Go("actor", func(a *schedtest.Actor) {
			ch := make(chan time.Time, 1)
			timer.C = ch
			ch <- time.Time{}
			a.Step("wait")
			<-timer.C
		})
	}, schedtest.Options{})
}

func TestTimerDuringSetup(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		ready := func(ch <-chan time.Time) bool {
			select {
			case <-ch:
				return true
			default:
				return false
			}
		}
		tm := time.NewTimer(time.Hour)
		ch := tm.C
		if ready(ch) || !tm.Reset(0) || !ready(ch) || ready(ch) {
			panic("reset")
		}
		if !ready(time.After(-1)) || !ready(time.NewTimer(0).C) {
			panic("not ready")
		}
		<-time.After(0)
		tm.Reset(-1)
		<-ch
		s.Go("check", func(*schedtest.Actor) {
			if ready(ch) || tm.Stop() {
				panic("duplicate delivery")
			}
		})
	})
}

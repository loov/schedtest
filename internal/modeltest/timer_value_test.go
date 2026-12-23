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

//go:build go1.28

package modeltest

import (
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestTimerCopy(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("copy", func(a *schedtest.Actor) {
			tm := time.NewTimer(time.Hour)
			tm.Stop()
			other := time.NewTimer(time.Hour)
			other.Stop()
			*other = *tm
			duplicate := *tm
			ticker := time.NewTicker(time.Hour)
			ticker.Stop()
			tk := *ticker
			a.Step("check copies")
			panicProgram(a, "time: Reset called on copied Timer", func() { duplicate.Reset(time.Second) })
			panicProgram(a, "time: Stop called on copied Timer", func() { other.Stop() })
			panicProgram(a, "time: Reset called on copied Ticker", func() { tk.Reset(time.Second) })
			tk.Stop()
		})
	})
}

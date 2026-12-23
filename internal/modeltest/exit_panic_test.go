package modeltest

import (
	"runtime"
	"testing"

	"github.com/loov/schedtest"
)

func TestExitDuringPanic(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			defer func() { runtime.Goexit() }()
			panic("superseded")
		})
		s.Go("", func(*schedtest.Actor) {
			defer func() { runtime.Goexit() }()
			var p *int
			*p = 1
		})
	}, schedtest.Options{})
}

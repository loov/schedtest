package modeltest

import (
	"os"
	"testing"

	"github.com/loov/schedtest"
)

type environmentReader struct{}

func (environmentReader) Read() int { return len(os.Getenv("SCHEDTEST_VARIABLE")) }

func TestUnreachableInvoke(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var r interface{ Read() int } = environmentReader{}
		s.Go("", func(*schedtest.Actor) {
			if false {
				r.Read()
			}
			if r == nil {
				panic("nil reader")
			}
		})
	}, schedtest.Options{})
}

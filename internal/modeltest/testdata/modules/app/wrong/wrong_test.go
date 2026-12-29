package wrong

import (
	"testing"

	"broken"

	"github.com/loov/schedtest"
)

func Test(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var x broken.B
		s.Go("a", func(*schedtest.Actor) { x.N-- })
	}, schedtest.Options{})
}

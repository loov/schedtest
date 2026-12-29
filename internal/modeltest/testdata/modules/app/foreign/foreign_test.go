//go:build cgo

package foreign

import (
	"testing"

	"native"

	"github.com/loov/schedtest"
)

func Test(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var x native.N
		s.Go("a", func(*schedtest.Actor) { x.V-- })
	}, schedtest.Options{})
}

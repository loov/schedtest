//go:build cgo

package foreign

import (
	"strings"
	"testing"

	"native"

	"github.com/loov/schedtest"
)

func Test(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var x native.N
		s.Go("a", func(*schedtest.Actor) { x.V-- })
	})
	if err == nil || !strings.Contains(err.Error(), "native.go:10:1: model: cannot check the contracts of native, which uses cgo") {
		t.Error(err)
	}
}

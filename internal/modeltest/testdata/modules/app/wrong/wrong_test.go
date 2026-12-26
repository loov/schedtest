package wrong

import (
	"strings"
	"testing"

	"broken"

	"github.com/loov/schedtest"
)

func Test(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var x broken.B
		s.Go("a", func(*schedtest.Actor) { x.N-- })
	})
	if err == nil || !strings.Contains(err.Error(), "broken.go:6:1: unknown directive //schedtest:invarient") {
		t.Error(err)
	}
}

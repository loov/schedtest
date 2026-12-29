package target

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestTarget runs with GOOS=plan9 and GOARCH=386 in the environment of a
// binary built for this machine. The model must load the files that
// the binary was built from.
func TestTarget(t *testing.T) {
	schedtest.CheckCase(t, system(), func(s *schedtest.Scenario, want string) {
		s.Go("read", func(*schedtest.Actor) {
			if system() != want {
				panic("model loaded the files of another system")
			}
		})
	}, schedtest.Options{})
}

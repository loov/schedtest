package target

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestTarget runs with GOOS=plan9 and GOARCH=386 in the environment of a
// binary built for this machine. The interpreter must load the files that
// the binary was built from.
func TestTarget(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
			if system() != "host" {
				panic("interpreter loaded the files of another system")
			}
		})
	}, schedtest.Options{})
}

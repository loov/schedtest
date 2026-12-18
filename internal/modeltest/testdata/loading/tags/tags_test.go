package tags

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestTags runs with -tags schedtestprobe. The interpreter must load the
// same file the test binary was built from.
func TestTags(t *testing.T) {
	if value() != 2 {
		t.Fatal("test binary built without the probe tag")
	}
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
			if value() != 2 {
				panic("interpreter loaded the untagged file")
			}
		})
	}, schedtest.Options{})
}

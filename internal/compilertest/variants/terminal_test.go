package variants

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func stop() {}

func rejectSuffix(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		n := a.Choose("n", 2)
		stop()
		if n == 1 {
			panic("unreachable")
		}
	})
}

func TestRejectedSuffix(t *testing.T) {
	cfg := schedtest.ModelConfig{Reject: []string{"variants.stop"}}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}, func(t *testing.T) {
		m, err := cfg.Compile(rejectSuffix)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: "0,0.1"})
		if _, ok := errors.AsType[schedtest.Violation](err); !ok {
			t.Error(err)
		}
	})
}

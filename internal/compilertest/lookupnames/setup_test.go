package lookupnames

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/boundary/external"
)

type string struct{}

func TestNames(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		cfg := schedtest.ModelConfig{MaxInstructions: 10000}
		if got := cfg.Check(t, external.Named, schedtest.Options{}); !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
	})
}

func TestLocal(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		got := schedtest.Check(t, func(s *schedtest.Scenario) {
			s.Go("one", func(*schedtest.Actor) {})
		}, schedtest.Options{})
		if !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
	})
}

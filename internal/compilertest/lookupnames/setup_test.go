package lookupnames

import (
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/boundary/external"
)

type string struct{}

func TestNames(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		cfg := st.ModelConfig{MaxInstructions: 10000}
		if got := cfg.Check(t, external.Named, st.Options{}); !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
	})
}

func TestLocal(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		got := st.Check(t, func(s *st.Scenario) {
			s.Go("one", func(*st.Actor) {})
		}, st.Options{})
		if !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
	})
}

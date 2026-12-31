package blockkey

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/boundary/external"
)

// This declaration is legal in the package that receives the block table.
type uint64 struct{}

func TestBlockKey(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		cfg := schedtest.ModelConfig{MaxInstructions: 10000}
		if got := cfg.Check(t, external.Named, schedtest.Options{}); !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
	})
}

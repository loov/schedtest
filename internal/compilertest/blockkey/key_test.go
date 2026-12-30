package blockkey

import (
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/boundary/external"
)

// This declaration is legal in the package that receives the block table.
type uint64 struct{}

func TestBlockKey(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		cfg := st.ModelConfig{MaxInstructions: 10000}
		if got := cfg.Check(t, external.Named, st.Options{}); !got.Complete || got.Runs != 1 {
			t.Fatal(got)
		}
	})
}

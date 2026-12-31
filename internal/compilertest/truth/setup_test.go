package truth

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/boundary/external"
)

const true = false

func TestShared(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		cfg := schedtest.ModelConfig{SharedMemory: 1 == 1}
		if _, err := cfg.Compile(external.Named); err != nil {
			t.Fatal(err)
		}
	})
}

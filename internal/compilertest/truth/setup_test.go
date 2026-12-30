package truth

import (
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/boundary/external"
)

const true = false

func TestShared(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		cfg := st.ModelConfig{SharedMemory: 1 == 1}
		if _, err := cfg.Compile(external.Named); err != nil {
			t.Fatal(err)
		}
	})
}

package external_test

import (
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/boundary/external"
)

func TestNamed(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		stats := st.Check(t, external.Named, st.Options{})
		if !stats.Complete || stats.Steps != 2 {
			t.Fatal(stats)
		}
	})
}

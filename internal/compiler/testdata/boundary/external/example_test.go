package external_test

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/boundary/external"
)

func TestNamed(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		stats := schedtest.Check(t, external.Named, schedtest.Options{})
		if !stats.Complete || stats.Steps != 2 {
			t.Fatal(stats)
		}
	})
}

package xtest_test

import (
	"testing"

	"github.com/loov/schedtest"
	"loading/xtest"
)

// TestExport calls a helper that only export_test.go declares.
func TestExport(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
			if xtest.Internal() != 7 {
				panic("wrong helper")
			}
		})
	}, schedtest.Options{})
}

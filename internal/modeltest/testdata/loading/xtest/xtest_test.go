package xtest_test

import (
	"testing"

	"loading/xtest"

	"github.com/loov/schedtest"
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

func TestOwnInitializer(t *testing.T) {
	m, err := schedtest.CompileCase(true, xtest.CheckClosed)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

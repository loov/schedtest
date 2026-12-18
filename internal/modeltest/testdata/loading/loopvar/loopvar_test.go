//go:build go1.21

// The build constraint sets this file's language version to Go 1.21, where
// a for loop shares one variable across iterations.
package loopvar

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestShared expects the Go 1.21 loop semantics in both runners.
func TestShared(t *testing.T) {
	var fs []func() int
	for i := 0; i < 2; i++ {
		fs = append(fs, func() int { return i })
	}
	if fs[0]() != 2 {
		t.Fatal("compiled with per-iteration loop variables")
	}
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		var fs []func() int
		for i := 0; i < 2; i++ {
			fs = append(fs, func() int { return i })
		}
		s.Go("read", func(*schedtest.Actor) {
			if fs[0]() != 2 {
				panic("interpreter used per-iteration loop variables")
			}
		})
	}, schedtest.Options{})
}

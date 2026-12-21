package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/typeonly"
)

// TestTypeInvariantOtherPackage checks the invariant of a type whose
// package the scenario uses for nothing else.
func TestTypeInvariantOtherPackage(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		p := &typeonly.Pair{}
		s.Go("a", func(*schedtest.Actor) { p.A = 1 })
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "Pair invariant p.A == p.B") {
		t.Fatal(err)
	}
}

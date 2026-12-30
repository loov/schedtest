package setupcase

import (
	"github.com/loov/schedtest/internal/fixturetest"
	"testing"
)

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Endless, OverBudget, Large, BadGroup, Divide, Bounds, Taken, Unknown)
}

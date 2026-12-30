package loops

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestDivisionFault(t *testing.T) {
	fixturetest.CheckFault(t, division, fixed_division_machineSSA, 0, nil)
}

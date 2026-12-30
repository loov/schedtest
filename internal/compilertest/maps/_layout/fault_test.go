package maps

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMissingReadFault(t *testing.T) {
	fixturetest.CheckFault(t, MissingRead, fixed_MissingRead_machineSSA, 1, nil)
}

func TestMissingWriteFault(t *testing.T) {
	fixturetest.CheckFault(t, MissingWrite, fixed_MissingWrite_machineSSA, 1, nil)
}

package maps

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMissingReadFault(t *testing.T) {
	fixturetest.CheckFault(t, MissingRead, snapshot_MissingRead_machineSSA, 1, nil)
}

func TestMissingWriteFault(t *testing.T) {
	fixturetest.CheckFault(t, MissingWrite, snapshot_MissingWrite_machineSSA, 1, nil)
}

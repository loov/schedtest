package setuplock

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Publish, fixturetest.Expected{States: 12, Steps: 20, Runs: 9, Paths: 16})
	fixturetest.Graph(t, Branch, fixturetest.Expected{States: 11, Steps: 18, Runs: 8, Paths: 16})
	fixturetest.Graph(t, Fresh, fixturetest.Expected{States: 24, Steps: 50, Runs: 27, Paths: 80})
	fixturetest.Graph(t, Overlap, fixturetest.Expected{States: 27, Steps: 50, Runs: 24, Paths: 55})
	fixturetest.Graph(t, Store, fixturetest.Expected{States: 7, Steps: 9, Runs: 3, Paths: 3})

}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RequireSnapshot(t, Conflict, Group, Repeated, Duplicate, Joined)
	fixturetest.RejectAtSource(t, Blocked, SetupTry)
	fixturetest.RequireSnapshot(t, WrongRead, WrongWrite, Different, TwoReaders, Loop, Lanes)
}

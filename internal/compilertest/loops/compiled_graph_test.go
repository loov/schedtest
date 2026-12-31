package loops

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, arithmetic, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, branch, fixturetest.Expected{States: 11, Steps: 13, Runs: 3, Paths: 3})
	fixturetest.Graph(t, writeHelper, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, capturedHelper, fixturetest.Expected{States: 2, Steps: 3, Runs: 2, Paths: 2})
	fixturetest.Graph(t, updates, fixturetest.Expected{States: 71, Steps: 118, Runs: 52, Paths: 140})
	fixturetest.Graph(t, reset, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, loopBranch, fixturetest.Expected{States: 5, Steps: 7, Runs: 3, Paths: 4})
	fixturetest.Graph(t, paired, fixturetest.Expected{States: 15, Steps: 24, Runs: 10, Paths: 20})
	fixturetest.SharedGraph(t, paired, fixturetest.Expected{States: 47, Steps: 64, Runs: 18, Paths: 36})
	fixturetest.Graph(t, capturedBound, fixturetest.Expected{States: 4, Steps: 4, Runs: 3, Paths: 3})
	fixturetest.SharedGraph(t, capturedBound, fixturetest.Expected{States: 16, Steps: 16, Runs: 3, Paths: 3})

}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, allocating)
	fixturetest.RequireSnapshot(t, changing, growingText, helperBudget)
	fixturetest.RejectAtSource(t, loopDeferred)
	fixturetest.RequireSnapshot(t, loopUnmatched, loopInitial, loopWrong, loopPartial, loopPartialHelper, loopRead)
	fixturetest.RequireSnapshot(t, unlimited, descending, overBudget, skipIncrement, skipTest, wrapping)
}

func TestLongLoops(t *testing.T) {
	// A slice read can add two shared accesses per iteration.
	for _, setup := range []fixturetest.Setup{word, narrow, wraps, helper, slice, nested, pointer} {
		fixturetest.Graph(t, setup, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1, CrosscheckSteps: 8192})
	}
}

// A call inside an invariant may reach a write. Reject it when the
// invariant runs, even if the call goes through a pointer.
func TestInvariantWrite(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			m, err := (schedtest.ModelConfig{Mode: mode}).Compile(checkWrite)
			if err != nil {
				t.Fatal(mode, err)
			}
			if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "changed shared state") {
				t.Fatal(mode, err)
			}
		}
	})
}

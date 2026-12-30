package structcase

import (
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	// At the second commit, pick no longer needs the input that distinguished 1+2 from 3+0.
	fixturetest.Graph(t, NestedBranches, fixturetest.Expected{States: 34, Steps: 46, Runs: 13, Paths: 16, Extra: 4})

	fixturetest.Graph(t, Closures, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	fixturetest.Graph(t, CounterPair, fixturetest.Expected{States: 10, Steps: 11, Runs: 2, Paths: 2})
	fixturetest.Graph(t, CapturedCell, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, SwitchClosure, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	fixturetest.Graph(t, ActorCapture, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	fixturetest.Graph(t, RepeatedLocalClosures, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Fields, fixturetest.Expected{States: 14, Steps: 20, Runs: 7, Paths: 8})
	fixturetest.Graph(t, Loop, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Nested, fixturetest.Expected{States: 38, Steps: 52, Runs: 15, Paths: 16})
	fixturetest.Graph(t, Results, fixturetest.Expected{States: 11, Steps: 11, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Repeat, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Initialized, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Escape, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, ElementArg, fixturetest.Expected{States: 12, Steps: 13, Runs: 4, Paths: 4})
	fixturetest.Graph(t, ArrayArg, fixturetest.Expected{States: 3, Steps: 3, Runs: 2, Paths: 2})
	fixturetest.Graph(t, RebindElement, fixturetest.Expected{States: 8, Steps: 8, Runs: 3, Paths: 3})
	fixturetest.Graph(t, BoundedIndex, fixturetest.Expected{States: 4, Steps: 4, Runs: 2, Paths: 2})

	fixturetest.Graph(t, BranchCalls, fixturetest.Expected{States: 101, Steps: 164, Runs: 67, Paths: 428})

	fixturetest.Graph(t, RecordClosure, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})

	fixturetest.Graph(t, Callback, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, GuardedCallback, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, SelectedCallback, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, WrappedCallback, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	fixturetest.Graph(t, InterfaceCall, fixturetest.Expected{States: 10, Steps: 13, Runs: 4, Paths: 4})
	fixturetest.Graph(t, DirectInterface, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, BranchReceiver, fixturetest.Expected{States: 9, Steps: 11, Runs: 3, Paths: 3})
	fixturetest.Graph(t, BranchCopies, fixturetest.Expected{States: 12, Steps: 15, Runs: 4, Paths: 4})
	fixturetest.Graph(t, ThreeReceivers, fixturetest.Expected{States: 8, Steps: 10, Runs: 3, Paths: 3})
	fixturetest.Graph(t, FiveReceivers, fixturetest.Expected{States: 17, Steps: 26, Runs: 10, Paths: 10})
	fixturetest.Graph(t, ThreeCallbacks, fixturetest.Expected{States: 8, Steps: 10, Runs: 3, Paths: 3})
	fixturetest.Graph(t, ForwardReceiver, fixturetest.Expected{States: 12, Steps: 15, Runs: 4, Paths: 4})
	fixturetest.Graph(t, DirectForward, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, ClosureForward, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, HelperReceiver, fixturetest.Expected{States: 10, Steps: 11, Runs: 2, Paths: 2})
	fixturetest.Graph(t, EscapeElementArg, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, GuardedIndex, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})

	fixturetest.Graph(t, ReturnClosure, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
}

func TestPayloadGraphs(t *testing.T) {
	fixturetest.Graph(t, PayloadTypes, fixturetest.Expected{States: 8, Steps: 13, Runs: 6, Paths: 6})
	fixturetest.Graph(t, PayloadReplacement, fixturetest.Expected{States: 4, Steps: 6, Runs: 3, Paths: 3})
	fixturetest.Graph(t, PayloadRuntime, fixturetest.Expected{States: 7, Steps: 11, Runs: 5, Paths: 5})
}

func TestStructDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Copy, ArrayCopy, WrongLock, Mutable, Contract, Ordered, Recursive, Other, Closure, Budget, NilElementResult, RepeatedCell)
	if reason := fixturetest.Reject(t, RepeatedCell); !strings.Contains(reason, "unsupported operation in loop") {
		t.Fatal("missing loop diagnostic", reason)
	}
}

package structcase

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCallsGraphs(t *testing.T) {
	fixturetest.CompareFrames(t, BranchLoop, fixturetest.Expected{States: 10, Steps: 13, Runs: 4, Paths: 4})
	fixturetest.CompareFrames(t, FramedCalls, fixturetest.Expected{States: 29, Steps: 36, Runs: 8, Paths: 8})
	fixturetest.CompareFrames(t, SharedReturns, fixturetest.Expected{States: 35, Steps: 35, Runs: 8, Paths: 8})
	fixturetest.CompareFrames(t, ReturnElement, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.CompareFrames(t, ReturnMoved, fixturetest.Expected{States: 23, Steps: 36, Runs: 14, Paths: 20})
	fixturetest.CompareFrames(t, Multi, fixturetest.Expected{States: 20, Steps: 23, Runs: 4, Paths: 4})
	fixturetest.CompareFrames(t, Ignored, fixturetest.Expected{States: 19, Steps: 25, Runs: 7, Paths: 8})
	fixturetest.CompareFrames(t, ReturnPair, fixturetest.Expected{States: 12, Steps: 13, Runs: 4, Paths: 4})
	fixturetest.CompareFrames(t, Records, fixturetest.Expected{States: 11, Steps: 14, Runs: 4, Paths: 4})
	fixturetest.CompareFrames(t, RecordLoop, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, FrameAddresses, fixturetest.Expected{States: 7, Steps: 9, Runs: 4, Paths: 4})
}

func TestCapturesGraphs(t *testing.T) {
	fixturetest.CompareFrames(t, FreshCells, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	fixturetest.Graph(t, CellPair, fixturetest.Expected{States: 6, Steps: 9, Runs: 4, Paths: 4})
	fixturetest.CompareFrames(t, PublishCell, fixturetest.Expected{States: 19, Steps: 28, Runs: 11, Paths: 20})
	fixturetest.CompareFrames(t, LocalClosures, fixturetest.Expected{States: 51, Steps: 104, Runs: 55, Paths: 280})
	fixturetest.CompareFrames(t, ViewCallbacks, fixturetest.Expected{States: 60, Steps: 122, Runs: 64, Paths: 280})
	fixturetest.Graph(t, PublishReturned, fixturetest.Expected{States: 19, Steps: 28, Runs: 11, Paths: 20})
	fixturetest.Graph(t, PublishTuple, fixturetest.Expected{States: 7, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, PublishScalar, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, PublishBorrow, fixturetest.Expected{States: 5, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, BorrowCell, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	fixturetest.Graph(t, SetupGetter, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, MixedBorrow, fixturetest.Expected{States: 5, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.CompareFrames(t, PointerResult, fixturetest.Expected{States: 10, Steps: 11, Runs: 4, Paths: 4})
}

func TestDefersGraphs(t *testing.T) {
	fixturetest.CompareFrames(t, DeferredPair, fixturetest.Expected{States: 61, Steps: 61, Runs: 16, Paths: 16})
	fixturetest.CompareFrames(t, DeferredElement, fixturetest.Expected{States: 60, Steps: 100, Runs: 42, Paths: 252})
	fixturetest.CompareFrames(t, DeferredReceive, fixturetest.Expected{States: 15, Steps: 23, Runs: 9, Paths: 18})
	fixturetest.CompareFrames(t, RecoveryWrites, fixturetest.Expected{States: 14, Steps: 17, Runs: 4, Paths: 4})
	// All four exits reach the outer choice. The managed call retains
	// five more states. Check every suffix of each merge.
	fixturetest.CompareFrames(t, NestedRecovery, fixturetest.Expected{States: 11, Steps: 15, Runs: 5, Paths: 8, Extra: 5})
}

func TestStackGraphs(t *testing.T) {
	fixturetest.CompareFrames(t, StackRoots, fixturetest.Expected{States: 40, Steps: 64, Runs: 26, Paths: 70})
	fixturetest.CompareFrames(t, StackSwapRoots, fixturetest.Expected{States: 40, Steps: 64, Runs: 26, Paths: 70})
	fixturetest.CompareFrames(t, StackLastOwner, fixturetest.Expected{States: 12, Steps: 16, Runs: 6, Paths: 6})
	fixturetest.CompareFrames(t, StackRootPrefix, fixturetest.Expected{States: 4, Steps: 4, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, StackFixedRoots, fixturetest.Expected{States: 27, Steps: 52, Runs: 26, Paths: 56})
	fixturetest.CompareFrames(t, StackCallers, fixturetest.Expected{States: 57, Steps: 97, Runs: 44, Paths: 110})
	fixturetest.CompareFrames(t, StackZeroFirst, fixturetest.Expected{States: 6, Steps: 6, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, StackZeroSecond, fixturetest.Expected{States: 6, Steps: 6, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, StackPointerCallers, fixturetest.Expected{States: 112, Steps: 196, Runs: 86, Paths: 3432})
	fixturetest.CompareFrames(t, StackPrivateCallers, fixturetest.Expected{States: 7, Steps: 7, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, StackChoice, fixturetest.Expected{States: 16, Steps: 18, Runs: 3, Paths: 3})
	fixturetest.CompareFrames(t, StackConsumedChoice, fixturetest.Expected{States: 17, Steps: 17, Runs: 3, Paths: 3})
	fixturetest.CompareFrames(t, StackPrivate, fixturetest.Expected{States: 8, Steps: 10, Runs: 3, Paths: 3})
	fixturetest.CompareFrames(t, StackMixed, fixturetest.Expected{States: 40, Steps: 64, Runs: 26, Paths: 70})
	fixturetest.CompareFrames(t, StackResult, fixturetest.Expected{States: 60, Steps: 100, Runs: 42, Paths: 252})
	fixturetest.CompareFrames(t, StackTupleCallers, fixturetest.Expected{States: 112, Steps: 196, Runs: 86, Paths: 3432})
	fixturetest.CompareFrames(t, StackDiscardTuple, fixturetest.Expected{States: 7, Steps: 7, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, PublishDepth, fixturetest.Expected{States: 8, Steps: 10, Runs: 4, Paths: 4})
}

func TestRecursionGraphs(t *testing.T) {
	fixturetest.CompareFrames(t, Recursion, fixturetest.Expected{States: 61, Steps: 75, Runs: 15, Paths: 15})
	fixturetest.CompareFrames(t, Trees, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, SwapDepths, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, DeepSum, fixturetest.Expected{States: 18, Steps: 18, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, StackWrite, fixturetest.Expected{States: 10, Steps: 13, Runs: 5, Paths: 5})
	fixturetest.CompareFrames(t, GuardPrefix, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, DeepTree, fixturetest.Expected{States: 66, Steps: 66, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, StackTreeChoice, fixturetest.Expected{States: 47, Steps: 68, Runs: 25, Paths: 27})
	fixturetest.CompareFrames(t, StackTreeRoots, fixturetest.Expected{States: 84, Steps: 144, Runs: 62, Paths: 924})
	fixturetest.CompareFrames(t, StackTreePrivate, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, DeepTreeRoots, fixturetest.Expected{States: 34, Steps: 34, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, ForwardTreeRoot, fixturetest.Expected{States: 18, Steps: 18, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, SilentTree, fixturetest.Expected{States: 10, Steps: 13, Runs: 5, Paths: 5})
	fixturetest.CompareFrames(t, ChannelTree, fixturetest.Expected{States: 11, Steps: 11, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, SilentRoot, fixturetest.Expected{States: 6, Steps: 7, Runs: 3, Paths: 3})
	// Depths zero, one and two visit one, three and seven calls.
	fixturetest.CompareFrames(t, GuardedTree, fixturetest.Expected{States: 13, Steps: 15, Runs: 3, Paths: 3})
	fixturetest.CompareFrames(t, ReturnGuard, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.CompareFrames(t, PointerDepth, fixturetest.Expected{States: 112, Steps: 116, Runs: 15, Paths: 15})
	fixturetest.CompareFrames(t, PointerResults, fixturetest.Expected{States: 32, Steps: 38, Runs: 10, Paths: 10})
	fixturetest.CompareFrames(t, MixedExitDepths, fixturetest.Expected{States: 38, Steps: 63, Runs: 29, Paths: 56})
	fixturetest.CompareFrames(t, ChosenExit, fixturetest.Expected{States: 24, Steps: 34, Runs: 16, Paths: 26})
}

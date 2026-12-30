//go:build !schedtest_ssa

package structcase

import (
	"embed"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

//go:embed _layout/*.go
var layouts embed.FS

func TestMain(*testing.M) {
	fixturetest.Main(
		fixturetest.Layouts(layouts),
		fixturetest.Frame(DeferredBounds, deferredBounds),
		fixturetest.Frame(DeferredDivide, divideResult),
		fixturetest.Frame(DeferPanic, deferredExit),
		fixturetest.Frame(DeferredReceivePanic, receiveResult),
		fixturetest.Frame(RecoverBool, reportFault),
		fixturetest.Frame(RecoveredResult, recoverResult),

		fixturetest.Frame(BranchLoop, pick),
		fixturetest.Frame(FramedCalls, pick),
		fixturetest.Frame(SharedReturns, pick),
		fixturetest.Frame(ReturnElement, pausedElement[int]),
		fixturetest.Frame(ReturnMoved, pausedElement[int]),
		fixturetest.Frame(Multi, double),
		fixturetest.Frame(Ignored, split[int]),
		fixturetest.Frame(ReturnPair, chooseElement),
		fixturetest.Frame(Records, forward),
		fixturetest.Frame(RecordLoop, bump),
		fixturetest.Frame(FrameAddresses, orderElements[int]),
		fixturetest.Frame(FramedFault, maybeFault),
		fixturetest.Frame(FramePairFault, pairFault),
		fixturetest.Frame(CallbackPanic, invokeThen[bool]),

		fixturetest.Frame(FreshCells, freshCell[int]),
		fixturetest.Frame(PublishCell, freshCell[int]),
		fixturetest.Frame(LocalClosures, pausedElement[int]),
		fixturetest.Frame(ViewCallbacks, pausedElement[int]),
		fixturetest.Frame(PublishBorrow, chooseElement),
		fixturetest.Frame(MixedBorrow, chooseElement),
		fixturetest.Frame(PointerResult, addressPair),

		fixturetest.Frame(DeferredPair, deferredPair),
		fixturetest.Frame(DeferredElement, deferredElement),
		fixturetest.Frame(DeferredReceive, receiveResult),
		fixturetest.Frame(RecoveryWrites, reportFault),
		fixturetest.Frame(RecoveryWrites, assignFault),
		fixturetest.Frame(NestedRecovery, outerFault),

		fixturetest.Frame(StackRoots, addDepth),
		fixturetest.Frame(StackSwapRoots, swapElements),
		fixturetest.Frame(StackLastOwner, readDepth),
		fixturetest.Frame(StackRootPrefix, enterDepth),
		fixturetest.Frame(StackFixedRoots, writeDepth),
		fixturetest.Frame(StackCallers, sumDepth),
		fixturetest.Frame(StackZeroFirst, sumDepth),
		fixturetest.Frame(StackZeroSecond, sumDepth),
		fixturetest.Frame(StackPointerCallers, resultDepth),
		fixturetest.Frame(StackPrivateCallers, resultDepth),
		fixturetest.Frame(StackChoice, sumDepth),
		fixturetest.Frame(StackConsumedChoice, sumDepth),
		fixturetest.Frame(StackPrivate, privateDepth),
		fixturetest.Frame(StackMixed, privateDepth),
		fixturetest.Frame(StackResult, resultDepth),
		fixturetest.Frame(StackTupleCallers, tupleDepth),
		fixturetest.Frame(StackDiscardTuple, tupleDepth),
		fixturetest.Frame(PublishDepth, pickDepth),

		fixturetest.Frame(Recursion, descend),
		fixturetest.Frame(Trees, twiceRec),
		fixturetest.Frame(SwapDepths, swapDepth),
		fixturetest.Frame(DeepSum, sumDepth),
		fixturetest.Frame(StackWrite, sumDepth),
		fixturetest.Frame(GuardPrefix, beforeGuard),
		fixturetest.Frame(DeepTree, twiceRec),
		fixturetest.Frame(StackTreeChoice, foldTree),
		fixturetest.Frame(StackTreeRoots, treeEnds),
		fixturetest.Frame(StackTreePrivate, consumeTree),
		fixturetest.Frame(DeepTreeRoots, treeEnds),
		fixturetest.Frame(ForwardTreeRoot, treeEnds),
		fixturetest.Frame(SilentTree, silentChild),
		fixturetest.Frame(ChannelTree, twiceRec),
		fixturetest.Frame(SilentRoot, silentRoot),
		fixturetest.Frame(GuardedTree, guardedTree),
		fixturetest.Frame(ReturnGuard, depthFlag),
		fixturetest.Frame(PointerDepth, rotateDepth),
		fixturetest.Frame(PointerResults, crossDepth),
		fixturetest.Frame(MixedExitDepths, mixedExit),
		fixturetest.Frame(ChosenExit, chooseExit),
	)
}

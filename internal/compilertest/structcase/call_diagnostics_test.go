package structcase

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCallDiagnostics(t *testing.T) {
	fixturetest.RequireFixed(t, UnboundedCall, LargeCall, ConditionalDefer)
	fixturetest.RequireFixed(t, BadDepth, TooDeep, Mutual, Increasing)
	fixturetest.RejectAtSource(t, SharedClosure, nilClosureResult, closureInLoop, replaceActor, writeActor, leakActor)
	fixturetest.RejectAtSource(t, EscapeField, RecordPointer, RecordAlias)
	fixturetest.RequireFixed(t, BranchWrite)
	fixturetest.RejectAtSource(t, ReplaceCallback, EscapeCallback, NilCallback)
	fixturetest.RejectAtSource(t, NilInterface, PointerInterface, ReadInterface, PartialSwitch, PointerSwitch, CapturedReceiver, LoopReceiver, ReadForward, PointerForward, LoopForward)
	fixturetest.RejectAtSource(t, ReplaceLocalView, RedirectLocalPointer, LateLocalPointer)
	fixturetest.RejectAtSource(t, ReplaceView, RedirectPointer)
	fixturetest.RejectInHelper(t, NilBorrow, badResult)
}

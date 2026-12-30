package structcase

import (
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCallDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, UnboundedCall, LargeCall, ConditionalDefer)
	fixturetest.RejectAtSource(t, BadDepth, TooDeep, Mutual, Increasing)
	fixturetest.RejectAtSource(t, SharedClosure, nilClosureResult, closureInLoop, replaceActor, writeActor, leakActor)
	fixturetest.RejectAtSource(t, BranchWrite, EscapeField, RecordPointer, RecordAlias)
	fixturetest.RejectAtSource(t, ReplaceCallback, EscapeCallback, NilCallback)
	fixturetest.RejectAtSource(t, NilInterface, PointerInterface, ReadInterface, PartialSwitch, PointerSwitch,
		CapturedReceiver, LoopReceiver, ReadForward, PointerForward, LoopForward)
	fixturetest.RejectAtSource(t, ReplaceLocalView, RedirectLocalPointer, LateLocalPointer)
	fixturetest.RejectAtSource(t, ReplaceView, RedirectPointer)
	if reason := fixturetest.Reject(t, NilBorrow); !strings.Contains(reason, "element.go:") {
		t.Fatalf("expected diagnostic at badResult, got %s", reason)
	}
}

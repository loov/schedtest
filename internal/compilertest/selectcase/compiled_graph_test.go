package selectcase

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, RecoverPanic, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, HelperRecover, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Alias, fixturetest.Expected{States: 6, Steps: 8, Runs: 3, Paths: 4})
	fixturetest.SharedGraph(t, Alias, fixturetest.Expected{States: 11, Steps: 16, Runs: 6, Paths: 12})
	fixturetest.Graph(t, Directional, fixturetest.Expected{States: 63, Steps: 160, Runs: 98, Paths: 1750})
	fixturetest.SharedGraph(t, Directional, fixturetest.Expected{States: 195, Steps: 560, Runs: 366, Paths: 0})
	fixturetest.Graph(t, LateChannel, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.SharedGraph(t, LateChannel, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Initial, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Disabled, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, DeferredProbe, fixturetest.Expected{States: 17, Steps: 26, Runs: 10, Paths: 16})
	fixturetest.Graph(t, DeferredOrder, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, DeferredOnly, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, DeferredHelper, fixturetest.Expected{States: 12, Steps: 18, Runs: 7, Paths: 11})
	fixturetest.Graph(t, ReverseClose, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, AtomicClose, fixturetest.Expected{States: 18, Steps: 26, Runs: 9, Paths: 16})
	fixturetest.SharedGraph(t, DeferredOrder, fixturetest.Expected{States: 4, Steps: 4, Runs: 1, Paths: 1})
	fixturetest.SharedGraph(t, DeferredOnly, fixturetest.Expected{States: 12, Steps: 18, Runs: 7, Paths: 10})
	fixturetest.SharedGraph(t, DeferredHelper, fixturetest.Expected{States: 21, Steps: 33, Runs: 13, Paths: 53})
	fixturetest.SharedGraph(t, AtomicClose, fixturetest.Expected{States: 28, Steps: 43, Runs: 16, Paths: 47})
	fixturetest.Graph(t, RecoverOnReturn, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, RecoverReplacement, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.SharedGraph(t, SharedClose, fixturetest.Expected{States: 17, Steps: 25, Runs: 10, Paths: 20})
	fixturetest.SharedGraph(t, SharedSend, fixturetest.Expected{States: 13, Steps: 19, Runs: 7, Paths: 18})
	fixturetest.Graph(t, ExpectOuter, fixturetest.Expected{States: 5, Steps: 6, Runs: 2, Paths: 2})
	fixturetest.Graph(t, UnexpectedHelper, fixturetest.Expected{States: 5, Steps: 6, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Signals, fixturetest.Expected{States: 18, Steps: 28, Runs: 11, Paths: 32})
	fixturetest.Graph(t, Relay, fixturetest.Expected{States: 23, Steps: 44, Runs: 22, Paths: 152})
	fixturetest.Graph(t, Pair, fixturetest.Expected{States: 9, Steps: 12, Runs: 5, Paths: 8})
	fixturetest.Graph(t, Poll, fixturetest.Expected{States: 22, Steps: 35, Runs: 16, Paths: 28})
	fixturetest.Graph(t, Closed, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Drain, fixturetest.Expected{States: 20, Steps: 32, Runs: 13, Paths: 39})
	fixturetest.Graph(t, Deliver, fixturetest.Expected{States: 9, Steps: 12, Runs: 4, Paths: 6})
}

func TestSharedChannels(t *testing.T) {
	fixturetest.Graph(t, SharedCallbackClose, fixturetest.Expected{States: 12, Steps: 16, Runs: 6, Paths: 6})
	fixturetest.SharedGraph(t, SharedCallbackClose, fixturetest.Expected{States: 55, Steps: 89, Runs: 37, Paths: 406})
	fixturetest.Graph(t, SharedSelectClose, fixturetest.Expected{States: 7, Steps: 10, Runs: 4, Paths: 4})
	fixturetest.SharedGraph(t, SharedSelectClose, fixturetest.Expected{States: 23, Steps: 38, Runs: 16, Paths: 56})
	fixturetest.Graph(t, SharedCASClose, fixturetest.Expected{States: 30, Steps: 44, Runs: 17, Paths: 40})
	fixturetest.SharedGraph(t, SharedCASClose, fixturetest.Expected{States: 55, Steps: 89, Runs: 37, Paths: 406})
	fixturetest.Graph(t, SharedLengthClose, fixturetest.Expected{States: 25, Steps: 35, Runs: 13, Paths: 23})
	fixturetest.SharedGraph(t, SharedLengthClose, fixturetest.Expected{States: 62, Steps: 102, Runs: 43, Paths: 827})
	fixturetest.Graph(t, SharedDefaultClose, fixturetest.Expected{States: 25, Steps: 35, Runs: 13, Paths: 17})
	fixturetest.SharedGraph(t, SharedDefaultClose, fixturetest.Expected{States: 70, Steps: 117, Runs: 50, Paths: 1556})
}

func TestChannelDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Records, Rebind, Pointers)
	fixturetest.RequireSnapshot(t, MixedClose, LoopClose, Both, CloseFirst, Twice, Later, ReboundAlias, AliasClose, Missing)
	fixturetest.RejectAtSource(t, FullSetup, BlockedSetup, ClosedSetup, ClosedTwiceSetup, DisabledPointer)
	fixturetest.RequireSnapshot(t, SendAfterSetup, CloseAfterSetup)
	fixturetest.RejectAtSource(t, DeferredLoop, DeferredRebind, DeferredPointer, DeferredClosure)
	fixturetest.RequireSnapshot(t, DeferredEarly, DeferredOther, DeferredLater, DeferredTwice, DeferredMix, DeferredNil, OptionalStore)
}

func TestPanicDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, PointerPanic, BoxedPanic, RecoverBuiltin, helperPointerPanic, MethodPanic)
	fixturetest.RejectAtSource(t, LateEffect, LateCall, RepeatedPanic, LatePointer)
	fixturetest.RequireSnapshot(t, HelperReplacement, ConditionalReplacement)
}

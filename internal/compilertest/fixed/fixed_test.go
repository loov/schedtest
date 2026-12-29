package fixed

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Conditional, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, SelectCall, fixturetest.Expected{States: 5, Steps: 7, Runs: 3, Paths: 3})
	fixturetest.Graph(t, Pause, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Unsupported)
	fixturetest.RejectAtSource(t,
		SharedArgs, LateStore, AliasArgs, PointerArg, HelperAliasArgs,
		HelperPointerArg, DynamicWidth, Repeated, NamedError,
	)
	fixturetest.RejectAtSource(t,
		Width, Precision, Index, AliasFormat, AliasOperand, Formatter,
		FormatterPointer, LocalFormat, LoopFormat, RepeatedQuote,
		GenericFormat, GenericOperand, SideEffectFormat,
	)
}

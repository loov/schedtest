package scalars

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Conditional, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, SelectCall, fixturetest.Expected{States: 5, Steps: 7, Runs: 3, Paths: 3})
	fixturetest.Graph(t, Pause, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RequireSnapshot(t, Repeated, LoopFormat)
	fixturetest.RejectAtSource(t, Unsupported)
	fixturetest.RejectAtSource(t,
		SharedArgs, LateStore, AliasArgs, PointerArg, HelperAliasArgs,
		HelperPointerArg, DynamicWidth, NamedError,
	)
	fixturetest.RejectAtSource(t,
		Width, Precision, Index, AliasFormat, AliasOperand, Formatter,
		FormatterPointer, LocalFormat, RepeatedQuote,
		GenericFormat, GenericOperand, SideEffectFormat,
	)
}

func TestAssertionReplay(t *testing.T) {
	for _, test := range []struct {
		setup             func(*schedtest.Scenario)
		schedule, message string
	}{
		{Assert, "0,0.2", "count 2 9223372036854775808 false"},
		{Assert, "0,0.3,0", "prior=1 byte=int8 ready=true %"},
		{FormatPause, "0,0,0,0", `0 true "á🦦\x00"`},
		{FormatPause, "0,0.1,0,0", `got 1 true "á🦦\x00" 3`},
		{HelperValues, "0,0", "n=3 prior=7 ready=true"},
		{NamedAssertion, "0,0,0", "scalars.code -1 -1 true"},
	} {
		m, err := (schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(test.setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: test.schedule})
		if got, ok := errors.AsType[schedtest.Violation](err); !ok || !strings.HasSuffix(string(got), test.message) {
			t.Fatal(test.schedule, err)
		}
	}
}

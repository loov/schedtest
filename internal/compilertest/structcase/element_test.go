package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseArguments(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, tc := range []struct {
			setup func(*schedtest.Scenario)
			runs  int
			all   int
		}{
			{Callback, 2, 2}, {GuardedCallback, 2, 2}, {SelectedCallback, 2, 2}, {WrappedCallback, 2, 2},
			{ArrayArg, 2, 2}, {ElementArg, 4, 4}, {RebindElement, 3, 3},
			{EscapeElementArg, 1, 1}, {ReturnElement, 2, 2}, {ReturnPair, 4, 4}, {ReturnClosure, 1, 1}, {ReturnMoved, 14, 20},
			{FreshCells, 2, 2}, {CellPair, 4, 4}, {PublishCell, 11, 20},
			{PublishScalar, 1, 1}, {PublishBorrow, 2, 2}, {BorrowCell, 2, 2},
			{SetupGetter, 1, 1}, {MixedBorrow, 2, 2}, {PointerResult, 4, 4},
			{CounterPair, 2, 2},
		} {
			m, err := schedtest.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range []schedtest.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
				want := tc.runs
				if o.Exhaustive {
					want = tc.all
				}
				if got, err := m.Explore(o); err != nil || !got.Complete || got.Runs != want {
					t.Fatal(o, got, err)
				}
			}
		}
	})
}

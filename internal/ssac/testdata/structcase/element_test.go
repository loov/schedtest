package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseArguments(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, tc := range []struct {
			setup func(*st.Scenario)
			runs  int
		}{
			{Callback, 2}, {GuardedCallback, 2}, {SelectedCallback, 2}, {WrappedCallback, 2},
			{ArrayArg, 2}, {ElementArg, 4}, {RebindElement, 3},
		} {
			m, err := st.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range []st.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
				if got, err := m.Explore(o); err != nil || !got.Complete || got.Runs != tc.runs {
					t.Fatal(o, got, err)
				}
			}
		}
	})
}

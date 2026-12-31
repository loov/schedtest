package native

import (
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// TestNegativeOptions checks that every engine rejects negative limits with
// an error naming the field instead of treating them inconsistently.
func TestNegativeOptions(t *testing.T) {
	for _, tt := range []struct {
		opts Options
		want string
	}{
		{Options{MaxRuns: -1}, "MaxRuns"},
		{Options{MaxSteps: -1}, "MaxSteps"},
		{Options{Workers: -1}, "Workers"},
		{Options{ExpectedStates: -1, Reduction: search.ReductionDynamicOrder}, "ExpectedStates"},
		{Options{TimeLimit: -time.Second}, "TimeLimit"},
		{Options{PreemptionBound: new(-1)}, "PreemptionBound"},
		{Options{MaxBytes: -1}, "MaxBytes"},
	} {
		if _, err := twoWriters().Explore(tt.opts); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("value %+v: %v", tt.opts, err)
		}
		if mode := twoWriters().Explain(tt.opts); !strings.Contains(mode, tt.want) {
			t.Errorf("explain %+v: %s", tt.opts, mode)
		}
		_, err := Explore(t, func(s *Scenario) { s.Go("a", func(a *Actor) { a.Step("x") }) }, tt.opts)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("native %+v: %v", tt.opts, err)
		}
	}
}

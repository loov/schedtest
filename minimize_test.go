package schedtest

import (
	"strings"
	"testing"
)

// TestMinimizeSwitches checks that rearranging a failing schedule can reduce
// actor switches without deleting steps.
func TestMinimizeSwitches(t *testing.T) {
	f := Failure{Cause: Fault("failed"), Path: []Choice{{Actor: 0}, {Actor: 1}, {Actor: 0}, {Actor: 1}}}
	f.minimize(func(p []Choice) *Failure {
		if len(p) < 4 {
			return nil
		}
		return &Failure{Path: p, Cause: f.Cause}
	})
	if Schedule(f.Shorter) != "0,0,1,1" || !strings.Contains(f.Error(), "3 to 1 actor switches") {
		t.Fatal(&f)
	}
}

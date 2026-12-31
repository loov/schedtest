package schedtest

import (
	"testing"
)

// TestCheckAcceptsTB checks that the interpreted entry points run under a
// benchmark or any other testing.TB.
func TestCheckAcceptsTB(t *testing.T) {
	var tb testing.TB = t
	if st := Check(tb, func(s *Scenario) { s.Go("a", func(*Actor) {}) }, Options{}); !st.Complete {
		t.Fatal(st)
	}
	if st := CheckCase(tb, 1, func(s *Scenario, n int) { s.Go("a", func(*Actor) {}) }, Options{}); !st.Complete {
		t.Fatal(st)
	}
}

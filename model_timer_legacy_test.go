package schedtest

import (
	"testing"
	"time"
)

// TestLegacyTimerStop checks timer channels for modules before Go 1.23,
// where Stop leaves a delivered value in the buffered channel and reports
// that the timer already fired.
func TestLegacyTimerStop(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		tm := time.NewTimer(time.Millisecond)
		s.Go("stop", func(*Actor) {
			time.Sleep(2 * time.Millisecond)
			if tm.Stop() {
				panic("stopped a fired timer")
			}
			<-tm.C
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.model.legacyTimers = true
	if _, err := m.Explore(Options{}); err != nil {
		t.Fatal(err)
	}
	for version, want := range map[string]bool{"": false, "1.22": true, "1.22.5": true, "1.23": false, "1.26.0": false} {
		if got := legacyTimers(version); got != want {
			t.Errorf("%q: got %v", version, got)
		}
	}
}

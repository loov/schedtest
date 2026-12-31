package effects

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest/native"

	"github.com/loov/schedtest"
)

func compareNativeTraces(t *testing.T, setup func(*schedtest.Scenario), runs int) {
	t.Helper()
	want := compareSpecializedTraces(t, setup, runs)
	var got [][]schedtest.Choice
	stats, err := native.Explore(t, setup, schedtest.Options{Exhaustive: true, Trace: func(p []schedtest.Choice) { got = append(got, slices.Clone(p)) }})
	if err != nil || !stats.Complete || !slices.EqualFunc(want, got, slices.Equal[[]schedtest.Choice]) {
		t.Fatalf("native traces %v, model %v, %+v, %v", got, want, stats, err)
	}
}

// Compare traces including entry and implicit synchronization points.
// Forcing an instruction limit selects the managed layout.
func compareSpecializedTraces(t *testing.T, setup func(*schedtest.Scenario), runs int) [][]schedtest.Choice {
	t.Helper()
	var want [][]schedtest.Choice
	for _, limit := range []int{10000, 0} {
		m, err := (schedtest.ModelConfig{MaxInstructions: limit}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		var traces [][]schedtest.Choice
		stats, err := m.Explore(schedtest.Options{Exhaustive: true, Trace: func(p []schedtest.Choice) { traces = append(traces, slices.Clone(p)) }})
		if err != nil || !stats.Complete || stats.Runs != runs || len(traces) != runs {
			t.Fatalf("limit %d: %+v, %v, traces %v", limit, stats, err, traces)
		}
		if want == nil {
			want = traces
		} else if !slices.EqualFunc(want, traces, slices.Equal[[]schedtest.Choice]) {
			t.Fatalf("specialized traces %v, managed %v", traces, want)
		}
	}
	return want
}

func clockBeforeRelease(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *schedtest.Actor) {
		mu.Lock()
		a.Step("hold")
		_ = time.Now()
		mu.Unlock()
	})
	s.Go("second", func(a *schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func TestCompiledClockBeforeRelease(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(*schedtest.Scenario)
		runs  int
	}{
		"now":        {clockBeforeRelease, 16},
		"new":        {timerBeforeRelease, 16},
		"stop":       {stopBeforeRelease, 16},
		"receive":    {receiveBeforeRelease, 16},
		"arithmetic": {arithmeticBeforeRelease, 11},
	} {
		t.Run(name, func(t *testing.T) { compareSpecializedTraces(t, tc.setup, tc.runs) })
	}
}

func timerBeforeRelease(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *schedtest.Actor) {
		mu.Lock()
		a.Step("hold")
		_ = time.After(0)
		mu.Unlock()
	})
	s.Go("second", func(a *schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func stopBeforeRelease(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *schedtest.Actor) {
		timer := time.NewTimer(0)
		mu.Lock()
		a.Step("hold")
		timer.Stop()
		mu.Unlock()
	})
	s.Go("second", func(a *schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func receiveBeforeRelease(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *schedtest.Actor) {
		mu.Lock()
		<-time.After(0)
		mu.Unlock()
	})
	s.Go("second", func(a *schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

// Arithmetic on a Time does not read the current clock.
func arithmeticBeforeRelease(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *schedtest.Actor) {
		now := time.Now()
		mu.Lock()
		a.Step("hold")
		_ = now.IsZero()
		mu.Unlock()
	})
	s.Go("second", func(a *schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

package effects

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest/native"

	st "github.com/loov/schedtest"
)

func compareNativeTraces(t *testing.T, setup func(*st.Scenario), runs int) {
	t.Helper()
	want := compareSpecializedTraces(t, setup, runs)
	var got [][]st.Choice
	stats, err := native.Explore(t, setup, st.Options{Exhaustive: true, Trace: func(p []st.Choice) { got = append(got, slices.Clone(p)) }})
	if err != nil || !stats.Complete || !slices.EqualFunc(want, got, slices.Equal[[]st.Choice]) {
		t.Fatalf("native traces %v, model %v, %+v, %v", got, want, stats, err)
	}
}

// Compare traces including entry and implicit synchronization points.
// Forcing an instruction limit selects the managed layout.
func compareSpecializedTraces(t *testing.T, setup func(*st.Scenario), runs int) [][]st.Choice {
	t.Helper()
	var want [][]st.Choice
	for _, limit := range []int{10000, 0} {
		m, err := (st.ModelConfig{MaxInstructions: limit}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		var traces [][]st.Choice
		stats, err := m.Explore(st.Options{Exhaustive: true, Trace: func(p []st.Choice) { traces = append(traces, slices.Clone(p)) }})
		if err != nil || !stats.Complete || stats.Runs != runs || len(traces) != runs {
			t.Fatalf("limit %d: %+v, %v, traces %v", limit, stats, err, traces)
		}
		if want == nil {
			want = traces
		} else if !slices.EqualFunc(want, traces, slices.Equal[[]st.Choice]) {
			t.Fatalf("specialized traces %v, managed %v", traces, want)
		}
	}
	return want
}

func clockBeforeRelease(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *st.Actor) {
		mu.Lock()
		a.Step("hold")
		_ = time.Now()
		mu.Unlock()
	})
	s.Go("second", func(a *st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func TestCompiledClockBeforeRelease(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(*st.Scenario)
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

func timerBeforeRelease(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *st.Actor) {
		mu.Lock()
		a.Step("hold")
		_ = time.After(0)
		mu.Unlock()
	})
	s.Go("second", func(a *st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func stopBeforeRelease(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *st.Actor) {
		timer := time.NewTimer(0)
		mu.Lock()
		a.Step("hold")
		timer.Stop()
		mu.Unlock()
	})
	s.Go("second", func(a *st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func receiveBeforeRelease(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *st.Actor) {
		mu.Lock()
		<-time.After(0)
		mu.Unlock()
	})
	s.Go("second", func(a *st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

// Arithmetic on a Time does not read the current clock.
func arithmeticBeforeRelease(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("first", func(a *st.Actor) {
		now := time.Now()
		mu.Lock()
		a.Step("hold")
		_ = now.IsZero()
		mu.Unlock()
	})
	s.Go("second", func(a *st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

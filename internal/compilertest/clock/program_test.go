package clock

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestClock(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			m, err := (schedtest.ModelConfig{Mode: mode}).Compile(Sleepers)
			if err != nil {
				t.Fatal(mode, err)
			}
			var script schedtest.Script
			script.Run("long")
			script.Run("short")
			script.Advance(1)
			script.Run("short")
			script.Advance(1)
			script.Run("long")
			script.Run("short")
			path := script.Check(t, m)
			if len(path) != 7 {
				t.Fatal(mode, path)
			}
			before := m.Resume(m.Initial, path[0])
			after := m.Resume(before, schedtest.Choice{Actor: -1, Delay: 2})
			if m.Delay(before) != 2 || m.Delay(after) != 0 || m.Check(after) != nil {
				t.Fatal(mode, before, after)
			}
			if label, n := m.Offer(before, 0); label != "sleep" || n != 0 {
				t.Fatal(mode, label, n)
			}
			if label, n := m.Offer(after, 0); label != "wake" || n != 1 {
				t.Fatal(mode, label, n)
			}
			if diff := m.Changes(before, after); len(diff) != 1 || diff[0] != (schedtest.Change{Field: "clock", Before: "1", After: "3"}) {
				t.Fatal(mode, diff)
			}
			if got := m.Search(t, schedtest.Options{Exhaustive: true}); !got.Complete || got.Runs != 32 {
				t.Fatal(mode, got)
			}
		}
		m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(Sleepers)
		if err != nil {
			t.Fatal(err)
		}
		full := m.Search(t, schedtest.Options{})
		if got := m.Search(t, schedtest.Options{Compact: true, Audit: true}); got != full {
			t.Fatal(got, full)
		}
		for _, r := range []schedtest.Reduction{schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			if got := m.Search(t, schedtest.Options{Reduction: r, Verify: true}); !got.Complete {
				t.Fatal(r, got)
			}
		}
	})
}

func TestClockHistory(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(DelayedWrite)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		failure, ok := errors.AsType[*schedtest.Failure](err)
		if !ok || len(failure.Events) != 5 || failure.Path[1].Actor != -1 || failure.Path[1].Delay != 2 || !strings.Contains(err.Error(), "after wake") {
			t.Fatal(err)
		}
		for i, prev := range []int{1, 3, 4} {
			if !slices.Equal(failure.Events[i+2].Causes, []int{prev}) {
				t.Fatal(failure.Events)
			}
		}
	})
}

func TestArithmetic(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			cfg := schedtest.ModelConfig{Mode: mode}
			for _, f := range []func(*schedtest.Scenario){Elapsed, Extremes} {
				m, err := cfg.Compile(f)
				if err != nil {
					t.Fatal(mode, err)
				}
				if got := m.Search(t, schedtest.Options{Exhaustive: true}); !got.Complete {
					t.Fatal(mode, got)
				}
			}
			m, err := cfg.Compile(OutOfRange)
			if err != nil {
				t.Fatal(mode, err)
			}
			if _, err := m.Explore(schedtest.Options{}); !errors.As(err, new(schedtest.Limitation)) {
				t.Fatal(mode, err)
			}
		}
	})
}

func TestOneShot(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			m, err := (schedtest.ModelConfig{Mode: mode}).Compile(ReusedChannel)
			if err != nil {
				t.Fatal(mode, err)
			}
			_, err = m.Explore(schedtest.Options{})
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || f.Cause != schedtest.Deadlock(0) || len(f.Path) != 2 || f.Path[1].Label != "channel" {
				t.Fatal(mode, err)
			}
		}
	})
}

package example

import (
	"testing"

	"github.com/loov/schedtest"
)

// step offers one step and then ends in the state that terminal checks.
func step(t *testing.T, terminal func(int) error) {
	schedtest.Machine[int]{
		Actors: 1,
		Offer: func(s, _ int) (string, int) {
			if s == 0 {
				return "step", 1
			}
			return "", 0
		},
		Resume:   func(int, schedtest.Choice) int { return 1 },
		Terminal: terminal,
	}.Search(t, schedtest.Options{})
}

func TestFatal(t *testing.T) {
	schedtest.Test(t, func(s *schedtest.Scenario) {
		s.Go("a", func(a *schedtest.Actor) { a.Fatal("boom") })
	}, schedtest.Options{})
}

func TestNativeDeadlock(t *testing.T) {
	schedtest.Test(t, func(s *schedtest.Scenario) {
		ch := make(chan int)
		s.Stop = func() { close(ch) }
		s.Go("a", func(a *schedtest.Actor) {
			if a.Step("recv") {
				<-ch
			}
		})
	}, schedtest.Options{})
}

func TestLinear(t *testing.T) {
	step(t, func(s int) error {
		if s == 0 {
			return nil
		}
		history := []schedtest.Operation[int, int]{{Start: 0, End: 1, Input: 1, Output: 2}}
		_, err := schedtest.Linearize(0, history, func(r, in int) (int, int) { return r, in })
		return err
	})
}

func TestReference(t *testing.T) {
	step(t, func(s int) error {
		if s == 0 {
			return nil
		}
		return schedtest.Violation("reference mismatch: got 2 at 1")
	})
}

func TestProgress(t *testing.T) {
	schedtest.Machine[int]{
		Actors: 1,
		Offer: func(s, _ int) (string, int) {
			if s == 0 {
				return "step", 1
			}
			return "", 0
		},
		Resume:     func(int, schedtest.Choice) int { return 1 },
		Eventually: func(int) bool { return false },
	}.Search(t, schedtest.Options{})
}

func TestCycle(t *testing.T) {
	schedtest.Machine[int]{
		Actors:     1,
		Offer:      func(int, int) (string, int) { return "spin", 1 },
		Resume:     func(s int, _ schedtest.Choice) int { return 1 - s },
		Eventually: func(int) bool { return false },
	}.Search(t, schedtest.Options{})
}

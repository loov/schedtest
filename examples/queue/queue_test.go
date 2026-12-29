// Package queue checks a one-slot queue against a sequential model.
package queue

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/linear"
)

// The queue holds positive integers. Zero means the slot is empty.
const pop = 0

// result records whether a call succeeded and what a pop returned.
type result struct {
	Value int
	OK    bool
}

// step describes one call in isolation. A push fails if the slot is full.
func step(slot, input int) (int, result) {
	if input == pop {
		return 0, result{Value: slot, OK: slot != 0}
	}
	if slot != 0 {
		return slot, result{}
	}
	return input, result{OK: true}
}

// TestQueue checks that some sequential order explains every observed result.
func TestQueue(t *testing.T) {
	schedtest.RunTest(t, testQueue)
}

func testQueue(t *testing.T) {
	spec := linear.Spec[int, int, int, result]{
		Initial: func(first int) int { return first },
		Step:    step,
		Setup: func(s *schedtest.Scenario, h *schedtest.History[int, result], p *linear.Plan[int, int]) {
			q := make(chan int, 1)
			if p.Config != 0 {
				q <- p.Config
			}
			linear.Run(s, h, p, func(input int) result {
				if input == pop {
					select {
					case v := <-q:
						return result{Value: v, OK: true}
					default:
						return result{}
					}
				}
				select {
				case q <- input:
					return result{OK: true}
				default:
					return result{}
				}
			})
		},
	}

	// Each actor makes one call, choosing between a pop and two pushes.
	for _, tc := range []struct {
		name  string
		first int
	}{{"empty", 0}, {"full", 7}} {
		t.Run(tc.name, func(t *testing.T) {
			c := linear.Case[int, int]{Config: tc.first, Actors: linear.Repeat(2, 1, pop, 1, 2)}
			spec.Check(t, c, schedtest.Options{})
		})
	}
}

// Package philosophers explores the dining philosophers problem from
// section 4.5 of Allen Downey's The Little Book of Semaphores.
package philosophers

import (
	"errors"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

const diners = 5

// rules sets the seat limit and fork order. By default all five
// philosophers can sit down and each reaches for fork i first.
type rules struct {
	seats        int
	reverseFirst bool
}

// dine gives each philosopher one meal. Philosopher i shares fork i
// with the previous philosopher and fork i+1 with the next.
func dine(s *schedtest.Scenario, r rules) {
	var forks [diners]sync.Mutex
	var seats chan struct{}
	if r.seats > 0 {
		seats = make(chan struct{}, r.seats)
	}

	s.Group("philosopher", diners, func(a *schedtest.Actor) {
		i := a.Index()
		first, second := i, (i+1)%diners
		if i == 0 && r.reverseFirst {
			first, second = second, first
		}

		if seats != nil {
			seats <- struct{}{}
		}
		forks[first].Lock()
		forks[second].Lock()
		a.Step("eat")
		forks[second].Unlock()
		forks[first].Unlock()
		if seats != nil {
			<-seats
		}
	})
}

// TestDeadlock checks that each philosopher is waiting for the next one,
// including the last philosopher waiting for the first.
func TestDeadlock(t *testing.T) {
	schedtest.RunTest(t, testDeadlock)
}

func testDeadlock(t *testing.T) {
	m, err := schedtest.CompileCase(rules{}, dine)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	failure, ok := errors.AsType[*schedtest.Failure](err)
	if !ok {
		t.Fatalf("expected a deadlock, got %v", err)
	}
	if _, ok := errors.AsType[schedtest.Deadlock](err); !ok || len(failure.WaitFor) != diners {
		t.Fatal(err)
	}
	t.Log("schedule", schedtest.Schedule(failure.Reproducer()))
	for i, edge := range failure.WaitFor {
		t.Log(edge)
		if edge.Actor != i || edge.AcquiredBy != (i+1)%diners {
			t.Fatalf("expected a circle of waits, got %v", failure.WaitFor)
		}
	}
}

// TestFourSeats leaves one fork available even if everyone seated holds one.
func TestFourSeats(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		schedtest.CheckCase(t, rules{seats: diners - 1}, dine, schedtest.Options{})
	})
}

// TestReverseOrder makes philosophers 0 and 1 compete for the same first
// fork. At least one philosopher must have both hands free.
func TestReverseOrder(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		schedtest.CheckCase(t, rules{reverseFirst: true}, dine, schedtest.Options{})
	})
}

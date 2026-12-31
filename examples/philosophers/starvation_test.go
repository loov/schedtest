package philosophers

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/machine"
)

// state records whether a philosopher has asked for or received both forks.
type state uint8

const (
	thinking state = iota
	hungry
	eating
)

// table models Tanenbaum's rule from section 4.5.5. A single mutex protects
// all five states, so each request or release takes one step.
type table [diners]state

// offer lets a philosopher ask for a meal or finish one. A hungry
// philosopher waits for a neighbor to grant both forks.
func (s table) offer(i int) (string, int) {
	switch s[i] {
	case thinking:
		return "request", 1
	case eating:
		return "finish", 1
	}
	return "waiting", 0
}

// grant reserves both forks for i as soon as both neighbors let go.
func (s *table) grant(i int) {
	left, right := (i+diners-1)%diners, (i+1)%diners
	if s[i] == hungry && s[left] != eating && s[right] != eating {
		s[i] = eating
	}
}

// resume checks the requester on arrival and both neighbors on departure.
func (s table) resume(c schedtest.Choice) table {
	i := c.Actor
	if s[i] == thinking {
		s[i] = hungry
		s.grant(i)
	} else {
		s[i] = thinking
		s.grant((i + diners - 1) % diners)
		s.grant((i + 1) % diners)
	}
	return s
}

// check rejects a meal that would give the same fork to two neighbors.
func (s table) check() error {
	for i := range diners {
		if s[i] == eating && s[(i+1)%diners] == eating {
			return schedtest.Violation("neighbors share a fork")
		}
	}
	return nil
}

// TestStarvation finds a cycle in which philosopher 0 stays hungry even
// though every continuously runnable philosopher gets a turn.
func TestStarvation(t *testing.T) {
	m := machine.Machine[table]{
		Actors:     diners,
		Offer:      table.offer,
		Resume:     table.resume,
		Check:      table.check,
		Eventually: func(s table) bool { return s[0] == eating },
	}

	t.Run("search", func(t *testing.T) {
		_, err := m.Explore(schedtest.Options{WeakFair: true})
		cycle, ok := errors.AsType[schedtest.ProgressError](err)
		failure, isFailure := errors.AsType[*schedtest.Failure](err)
		if !ok || !isFailure || cycle.CycleStart < 0 {
			t.Fatalf("expected a starvation cycle, got %v", err)
		}
		// If 0 were still thinking, the scheduler simply skipped a turn.
		s := m.Initial
		for _, c := range failure.Path[:cycle.CycleStart] {
			s = m.Resume(s, c)
		}
		if s[0] != hungry {
			t.Fatal("cycle starts before philosopher 0 asks for a meal")
		}
	})

	t.Run("replay", func(t *testing.T) {
		// In section 4.5.6, 2 and 4 eat while 0, 1 and 3 wait.
		// Each finisher requests another meal before the next release.
		const start = "2,4,0,1,3"
		const repeat = "2,2,4,4,3,3,1,1"
		_, err := m.Explore(schedtest.Options{WeakFair: true, Schedule: start + "," + repeat})
		cycle, ok := errors.AsType[schedtest.ProgressError](err)
		if !ok || cycle.CycleStart != 5 {
			t.Fatalf("expected a cycle after five requests, got %v", err)
		}
		t.Logf("after %s, repeat %s", start, repeat)
	})
}

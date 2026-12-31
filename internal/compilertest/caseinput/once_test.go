package caseinput

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

// Only the call that runs the initializer can yield before closing ch.
func onceClose(s *schedtest.Scenario) {
	var once sync.Once
	var n int
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) {
		once.Do(func() { n = 1 })
		close(ch)
	})
	s.Go("read", func(*schedtest.Actor) {
		once.Do(func() { n = 2 })
		select {
		case <-ch:
		default:
			if n == 1 {
				panic("initialized before close")
			}
		}
	})
}

func TestOnceCompletion(t *testing.T) {
	fixturetest.RequireSnapshot(t, onceClose)
	// An explicit instruction limit forces independent managed frames.
	for _, cfg := range []schedtest.ModelConfig{{}, {MaxInstructions: 10000}} {
		m, err := cfg.Compile(onceClose)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range []string{"", "0,0,1,1,1"} {
			_, err = m.Explore(schedtest.Options{Schedule: schedule})
			if f, ok := errors.AsType[schedtest.Fault](err); !ok || !strings.HasSuffix(f.Error(), "panic: initialized before close") {
				t.Errorf("limit %d schedule %q: want read before close, got %v", cfg.MaxInstructions, schedule, err)
			}
		}

		// If read initializes first, close must finish in its Do step.
		state := m.Initial
		for _, id := range []int{1, 1, 1, 0, 0} {
			label, n := m.Offer(state, id)
			if n != 1 {
				t.Fatalf("limit %d: actor %d has %d choices", cfg.MaxInstructions, id, n)
			}
			state = m.Resume(state, schedtest.Choice{Actor: id, Label: label})
		}
		if label, n := m.Offer(state, 0); n != 0 {
			t.Errorf("limit %d: unexpected %q after completed Do", cfg.MaxInstructions, label)
		}
	}
}

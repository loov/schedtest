package model_test

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

type result struct {
	Value int
	OK    bool
}
type calls = schedtest.History[int, result]

// A positive input enqueues a value. Zero polls a one-element queue.
func queueStep(state, input int) (int, result) {
	if input == 0 {
		return 0, result{state, state != 0}
	}
	if state != 0 {
		return state, result{}
	}
	return input, result{OK: true}
}

func TestRecordedCalls(t *testing.T) {
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, queueStep, func(s *schedtest.Scenario, h *calls) {
		var slot atomic.Int32
		s.Go(func() { id := h.Begin(7); h.End(id, result{OK: slot.CompareAndSwap(0, 7)}) })
		s.Go(func() { id := h.Begin(0); v := slot.Swap(0); h.End(id, result{int(v), v != 0}) })
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{Verify: true, DPOR: true})
}

func TestMissedRead(t *testing.T) {
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, queueStep, func(s *schedtest.Scenario, h *calls) {
		s.Go(func() {
			h.End(h.Begin(42), result{OK: true})
			h.End(h.Begin(0), result{})
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var violation schedtest.Violation
	if !errors.As(err, &violation) {
		t.Fatal(err)
	}
}

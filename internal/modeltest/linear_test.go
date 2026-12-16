package modeltest

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

type result struct {
	Value int
	OK    bool
}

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
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, queueStep, func(s *schedtest.Scenario, h *schedtest.History[int, result]) {
		var slot atomic.Int32
		s.Go("", func(*schedtest.Actor) { id := h.Begin(7); h.End(id, result{OK: slot.CompareAndSwap(0, 7)}) })
		s.Go("", func(*schedtest.Actor) { id := h.Begin(0); v := slot.Swap(0); h.End(id, result{int(v), v != 0}) })
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{Verify: true, Reduction: schedtest.ReductionDPOR})
}

func TestMPSCrsMC(t *testing.T) {
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, queueStep, func(s *schedtest.Scenario, h *schedtest.History[int, result]) {
		var q cursorQueue
		s.Go("", func(*schedtest.Actor) {
			id := h.Begin(42)
			h.End(id, result{OK: q.send(42)})
			id = h.Begin(0)
			h.End(id, q.tryRecv(true))
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if _, ok := errors.AsType[schedtest.Violation](err); !ok {
		t.Fatal(err)
	}
	replay, e := m.ReplayNative(t, err)
	if e != nil || !replay.Reproduced {
		t.Fatal(replay, e)
	}
}

func TestNativeProjection(t *testing.T) {
	m, err := (schedtest.ModelConfig{}).Compile(func(s *schedtest.Scenario) {
		var count atomic.Int32
		s.Go("", func(a *schedtest.Actor) {
			count.Add(1)
			if a.Choose("pick", 2) == 1 && count.Load() == 1 {
				panic("selected")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	r, e := m.ReplayNative(t, err)
	if e != nil || !r.Reproduced || r.Schedule != "0,0.1" {
		t.Fatal(e, r)
	}
}

func TestNativeReplacementMismatch(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"strconv.Itoa": schedtest.Replacement(fixedCode)}}
	m, err := cfg.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if externalCode() == "fixed" {
				panic("substitute")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	replay, e := m.ReplayNative(t, err)
	if e != nil || replay.Reference == nil || replay.Native != nil || replay.Reproduced || len(replay.Replacements) != 1 {
		t.Fatal(replay, e)
	}
}

func TestGroupReplay(t *testing.T) {
	m, err := (schedtest.ModelConfig{}).Compile(func(s *schedtest.Scenario) {
		s.Group("worker", 2, func(*schedtest.Actor) { panic("failed") })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	r, e := m.ReplayNative(t, err)
	if e != nil || !r.Reproduced {
		t.Fatal(e, r)
	}
}

func TestHistoryRejectsPrivateFields(t *testing.T) {
	type input struct{ hidden int }
	_, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0,
		func(n int, x input) (int, int) { return n, x.hidden },
		func(s *schedtest.Scenario, h *schedtest.History[input, int]) {
			s.Go("call", func(*schedtest.Actor) { h.End(h.Begin(input{}), 0) })
		})
	if err == nil || !strings.Contains(err.Error(), "history fields must be exported") {
		t.Fatal(err)
	}
}

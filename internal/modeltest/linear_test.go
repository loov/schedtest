package modeltest

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// result reports whether a queue operation succeeded and which value a poll
// returned.
type result struct {
	Value int
	OK    bool
}

// queueStep models a one-slot queue. A positive input tries to enqueue and
// zero polls the current value.
func queueStep(state, input int) (int, result) {
	if input == 0 {
		return 0, result{state, state != 0}
	}
	if state != 0 {
		return state, result{}
	}
	return input, result{OK: true}
}

// TestRecordedCalls checks histories from a concurrent atomic enqueue and poll
// against the one-slot specification.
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

// TestReplayNativeStepPanic checks that a panic in the reference step is
// reported by a native replay as it is by the search.
func TestReplayNativeStepPanic(t *testing.T) {
	step := func(int, int) (int, int) { panic("bad step") }
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
		s.Go("a", func(a *schedtest.Actor) { a.Step("call"); h.End(h.Begin(1), 1) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	if failure == nil {
		t.Fatal("missed the panic")
	}
	replay, err := m.ReplayNative(t, failure)
	if err != nil || !replay.Reproduced || !strings.Contains(replay.Native.Error(), "bad step") {
		t.Errorf("%+v, %v", replay, err)
	}
}

// TestMPSCrsMC finds a non-linearizable poll that misses a completed send
// after refreshing the cursor.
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

// TestCallsBackToBack checks that a write in another actor can start and end
// between two calls of one actor. The second call returns what the first
// one read, which is stale by then.
func TestCallsBackToBack(t *testing.T) {
	step := func(state, input int) (int, int) {
		if input != 0 {
			return input, 0
		}
		return state, state
	}
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
		var x atomic.Int32
		s.Go("read", func(*schedtest.Actor) {
			id := h.Begin(0)
			cached := int(x.Load())
			h.End(id, cached)
			h.End(h.Begin(0), cached)
		})
		s.Go("write", func(*schedtest.Actor) {
			id := h.Begin(1)
			x.Store(1)
			h.End(id, 0)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []schedtest.Options{{}, {Auto: true}, {Reduction: schedtest.ReductionDPOR}} {
		if _, err := m.Explore(o); err == nil || !strings.Contains(err.Error(), "not linearizable") {
			t.Errorf("reduction %v: %v", o.Reduction, err)
		}
	}
}

// TestNativeProjection checks that projecting model choices onto a native
// schedule reproduces the failure.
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

// TestNativeReplacementMismatch reports a disagreement when a replacement
// causes a failure the original function cannot reproduce.
func TestNativeReplacementMismatch(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"strconv.FormatInt": schedtest.Replacement(fixedCode)}}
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

// TestGroupReplay checks that native replay preserves the selected member of
// an actor group.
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

// TestHistoryRejectsPrivateFields rejects history values with fields the
// decoder cannot set.
func TestHistoryRejectsPrivateFields(t *testing.T) {
	// input contains an unexported field to exercise history validation.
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

// padded has a zero-length array that still takes one model word.
type padded struct {
	Pad   [0]int
	Value int
}

// echoStep returns the input as the result.
func echoStep(state, input int) (int, padded) { return state, padded{Value: input} }

// TestHistoryZeroArray checks that a zero-length array keeps later result
// fields aligned when the history is decoded.
func TestHistoryZeroArray(t *testing.T) {
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, echoStep, func(s *schedtest.Scenario, h *schedtest.History[int, padded]) {
		s.Go("", func(*schedtest.Actor) { id := h.Begin(5); h.End(id, padded{Value: 5}) })
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestLinearSymmetry checks the terminal history on ordinary snapshots
// even when the setup declares interchangeable lanes.
func TestLinearSymmetry(t *testing.T) {
	step := func(i, j int) (int, int) { return i, j }
	for _, setup := range []func(*schedtest.Scenario, *schedtest.History[int, int]){
		func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Group("worker", 2, func(*schedtest.Actor) { h.End(h.Begin(1), 1) })
		},
		func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			slots := make([]int, 2)
			for i := range slots {
				s.Go("actor", func(a *schedtest.Actor) { slots[i] = 1; h.End(h.Begin(1), slots[i]) })
			}
			schedtest.Lanes(s, 0, slots)
		},
	} {
		m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, step, setup)
		if err != nil {
			t.Fatal(err)
		}
		st, err := m.Explore(schedtest.Options{Symmetry: true})
		if err != nil || st.SymmetryDropped != "" {
			t.Error(st, err)
		}
		m, err = schedtest.CompileLinear(schedtest.ModelConfig{}, 0, func(i, j int) (int, int) { return i, j + 1 }, setup)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.Explore(schedtest.Options{Symmetry: true}); err == nil {
			t.Fatal("skipped linear check")
		}
	}
}

func clearHistory[T any](p *T) {
	*p = *new(T)
}

func TestHistoryZeroAssignment(t *testing.T) {
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0,
		func(state, input int) (int, int) { return state, input },
		func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			n := 42
			*h = schedtest.History[int, int]{}
			for range 2 {
				clearHistory(h)
			}
			s.Go("record", func(*schedtest.Actor) {
				if n != 42 {
					panic("overwrote captured variable")
				}
				h.End(h.Begin(n), 42)
			})
		})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

func operationOK() int          { return 1 }
func operationPanic() int       { panic(errors.New("bad step")) }
func operationStringPanic() int { panic("bad step") }

// Identical panic text can come from the actor or the specification.
// Replay must fail in the same phase even when the actor was replaced.
func TestReplayNativePanicOrigin(t *testing.T) {
	step := func(int, int) (int, int) { panic("bad step") }
	for _, tc := range []struct {
		actual, replacement string
		actorPanics         bool
	}{
		{"operationPanic", "operationOK", true},
		{"operationOK", "operationStringPanic", false},
	} {
		cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest." + tc.actual: tc.replacement}}
		m, err := schedtest.CompileLinearCase(cfg, 0, step, tc.actorPanics, func(s *schedtest.Scenario, h *schedtest.History[int, int], actorPanics *bool) {
			s.Go("actor", func(*schedtest.Actor) {
				id := h.Begin(1)
				if *actorPanics {
					h.End(id, operationPanic())
				} else {
					h.End(id, operationOK())
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		if r, err := m.ReplayNative(t, failure); err != nil || r.Native == nil || r.Reproduced {
			t.Errorf("%s: %+v, %v", tc.actual, r, err)
		}
	}
}

type badHistoryText int

func (x badHistoryText) String() string { panic(x) }

func TestHistoryFormatting(t *testing.T) {
	step := func(int, badHistoryText) (int, badHistoryText) { return 0, 1 }
	setup := func(s *schedtest.Scenario, h *schedtest.History[badHistoryText, badHistoryText]) {
		s.Go("op", func(*schedtest.Actor) { h.End(h.Begin(1), 2) })
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference} {
		m, err := schedtest.CompileLinear(schedtest.ModelConfig{Mode: mode}, 0, step, setup)
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		if _, ok := errors.AsType[schedtest.Violation](failure); !ok {
			t.Fatal(mode, failure)
		}
		r, err := m.ReplayNative(t, failure)
		if _, ok := errors.AsType[schedtest.Violation](r.Native); err != nil || !r.Reproduced || !ok {
			t.Fatal(mode, r, err)
		}
	}
}

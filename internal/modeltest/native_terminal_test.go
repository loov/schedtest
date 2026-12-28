package modeltest

import (
	"errors"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func nativeSpecInput() int   { return 1 }
func replacedSpecInput() int { return 2 }

func TestNativeSpecPanicValue(t *testing.T) {
	for _, replace := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Interpret: useInterpreter}
		if replace {
			cfg.Replace = map[string]string{"modeltest.nativeSpecInput": "replacedSpecInput"}
		}
		step := func(state, input int) (int, int) {
			if input == 1 {
				panic(1)
			}
			panic("1")
		}
		m, err := schedtest.CompileLinear(cfg, 0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Go("actor", func(a *schedtest.Actor) { h.End(h.Begin(nativeSpecInput()), 0) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || replay.Native == nil || replay.Reproduced == replace {
			t.Errorf("replace %t, reproduced %t, failure %v, native %v, err %v", replace, replay.Reproduced, failure, replay.Native, err)
		}
	}
}

func extraSpecStep(a *schedtest.Actor) { a.Step("more") }
func skipSpecStep(*schedtest.Actor)    {}

func TestNativeLinearCompletion(t *testing.T) {
	for _, partial := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Interpret: useInterpreter}
		if partial {
			cfg.Replace = map[string]string{"modeltest.extraSpecStep": "skipSpecStep"}
		}
		step := func(state, input int) (int, int) { return state, input }
		m, err := schedtest.CompileLinear(cfg, 0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Go("actor", func(a *schedtest.Actor) { h.End(h.Begin(1), 0); extraSpecStep(a) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || replay.Reproduced == partial || (replay.Native == nil) != partial {
			t.Errorf("partial %t, reproduced %t, failure %v, native %v, err %v", partial, replay.Reproduced, failure, replay.Native, err)
		}
	}
}

func TestNativeLinearProgress(t *testing.T) {
	for _, valid := range []bool{false, true} {
		step := func(state, input int) (int, int) {
			if valid {
				return state, 0
			}
			return state, input
		}
		m, err := schedtest.CompileLinear(schedtest.ModelConfig{Interpret: useInterpreter}, 0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Eventually(func() bool { return false })
			s.Go("actor", func(*schedtest.Actor) { h.End(h.Begin(1), 0) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || !replay.Reproduced || errors.As(replay.Native, new(schedtest.ProgressError)) != valid {
			t.Errorf("valid %t, reproduced %t, failure %v, native %v, err %v", valid, replay.Reproduced, failure, replay.Native, err)
		}
	}
}

func TestNativeSpecPanicGraph(t *testing.T) {
	f := func() {}
	// The model and its full-copy replay must agree on error identities
	// before the native run can test the different graph.
	freshEOF := errors.New("EOF")
	left, right := errors.New("x"), errors.New("x")
	shared, separate := errors.Join(left, left), errors.Join(left, right)
	for i, fail := range []func(int){
		func(x int) {
			if x == 1 {
				panic(io.EOF)
			}
			panic(freshEOF)
		},
		func(x int) {
			if x == 1 {
				panic(shared)
			}
			panic(separate)
		},
		func(int) { panic(errors.New("fresh")) },
		func(int) { panic(errors.Join(left, right)) },
		func(int) { panic(f) },
		func(int) { panic(math.NaN()) },
		func(int) { panic([]func(){f}) },
	} {
		cfg := schedtest.ModelConfig{Interpret: useInterpreter, Replace: map[string]string{"modeltest.nativeSpecInput": "replacedSpecInput"}}
		step := func(state, x int) (int, int) { fail(x); return state, 0 }
		m, err := schedtest.CompileLinear(cfg, 0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
			s.Go("actor", func(*schedtest.Actor) { h.End(h.Begin(nativeSpecInput()), 0) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, failure)
		if r.Reproduced || i < 2 && (err != nil || r.Native == nil) || i >= 2 && (err == nil || !strings.Contains(err.Error(), "cannot compare")) {
			t.Errorf("case %d, reproduced %t, err %.120v", i, r.Reproduced, err)
		}
	}
}

// sameText prints alike for all values.
type sameText int

func (sameText) String() string { return "same" }

// Both orders panic with the same type and text. Moving the read past the
// write changes the value, so the shorter schedule must use its own cause.
func TestNativeShorterPanic(t *testing.T) {
	step := func(state, input int) (int, int) {
		panic(sameText(input))
	}
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{Interpret: useInterpreter}, 0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
		x := 0
		s.Go("writer", func(a *schedtest.Actor) { a.Step("set"); x = 1 })
		s.Go("reader", func(*schedtest.Actor) { h.End(h.Begin(x), 0) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{Seed: 2})
	f, ok := errors.AsType[*schedtest.Failure](failure)
	if !ok || len(f.Shorter) == 0 {
		t.Fatalf("expected a reduced schedule, got %v", failure)
	}
	if replay, err := m.ReplayNative(t, f); err != nil || !replay.Reproduced {
		t.Errorf("reproduced %t, err %v", replay.Reproduced, err)
	}
}

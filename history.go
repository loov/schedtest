package schedtest

import (
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/model"
)

// History records call intervals. Share one history across the actors
// of a scenario. Its zero value is ready for use.
type History[I any, O comparable] struct {
	mu    sync.Mutex
	clock int
	calls []Operation[I, O]
}

// Begin records the input just before a call and returns its index.
func (h *History[I, O]) Begin(input I) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.calls) == 64 {
		panic("schedtest: history exceeds 64 calls")
	}
	h.clock++
	h.calls = append(h.calls, Operation[I, O]{Start: h.clock, Input: input})
	return len(h.calls) - 1
}

// End records the result of a call previously started with Begin.
func (h *History[I, O]) End(id int, output O) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id < 0 || id >= len(h.calls) || h.calls[id].End != 0 {
		panic("schedtest: invalid history index")
	}
	h.clock++
	h.calls[id].End = h.clock
	h.calls[id].Output = output
}

// Operations returns a snapshot in invocation order. An unfinished
// operation has End zero.
func (h *History[I, O]) Operations() []Operation[I, O] {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

// CompileLinear checks each completed execution against a deterministic
// sequential specification. Inputs and outputs may be booleans, integers,
// strings, arrays or structs of those values with exported fields.
func CompileLinear[S comparable, I any, O comparable](cfg ModelConfig, initial S, step func(S, I) (S, O), setup func(*Scenario, *History[I, O])) (Machine[ModelState], error) {
	return compileLinear(cfg, initial, step, setup, setup)
}

// CompileLinearCase supplies a fresh copy of input to each execution.
// T follows the same restrictions as a non-pointer CompileCase input.
func CompileLinearCase[S comparable, I any, O comparable, T any](cfg ModelConfig, initial S, step func(S, I) (S, O), input T, setup func(*Scenario, *History[I, O], *T)) (Machine[ModelState], error) {
	saved := input
	return compileLinear(cfg, initial, step, setup, func(s *Scenario, h *History[I, O]) {
		x := input
		setup(s, h, &x)
	}, reflect.ValueOf(&saved))
}

func compileLinear[S comparable, I any, O comparable](cfg ModelConfig, initial S, step func(S, I) (S, O), source any, setup func(*Scenario, *History[I, O]), extra ...reflect.Value) (Machine[ModelState], error) {
	if step == nil {
		return Machine[ModelState]{}, fmt.Errorf("schedtest: missing reference step")
	}
	p, err := model.Config(cfg).Compile(source, append([]reflect.Value{reflect.ValueOf([]Operation[I, O]{})}, extra...)...)
	if err != nil {
		return Machine[ModelState]{}, err
	}
	m := modelMachine(p)
	check := func(calls []Operation[I, O]) error {
		_, err := Linearize(initial, calls, step)
		if err != nil {
			return fmt.Errorf("%w: %+v", err, calls)
		}
		return nil
	}
	m.native = func(t *testing.T, f *Failure) (NativeReplay, error) {
		h := new(History[I, O])
		return nativeRunner(p, cfg, func(s *Scenario) { setup(s, h) }, func() error { return check(h.Operations()) })(t, f)
	}
	terminal := func(plan model.Machine) func(ModelState) error {
		return func(state ModelState) error {
			if err := plan.Terminal(state); err != nil {
				return err
			}
			var calls []Operation[I, O]
			plan.Operations(state, reflect.ValueOf(&calls).Elem())
			return check(calls)
		}
	}
	m.Terminal = terminal(p)
	ref := p.Reference
	p.Reference = func() model.Machine {
		plan := ref()
		plan.Terminal = terminal(plan)
		return plan
	}
	return m, nil
}

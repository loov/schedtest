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
	m.Terminal = linearTerminal(p, initial, step, cfg.Reference)
	ref := p.Reference
	p.Reference = func() model.Machine {
		plan := ref()
		plan.Terminal = linearTerminal(plan, initial, step, true)
		return plan
	}
	return m, nil
}

// Histories are recorded in invocation order. A call that starts and
// ends before another invocation has only one possible position. Stop
// at the first overlap, where guessing an order would lose alternatives.
type linearPrefix[S comparable, I any, O comparable] struct {
	buffer model.HistoryBuffer
	calls  []Operation[I, O]
	states []S
}

func (p *linearPrefix[S, I, O]) check(common int, initial S, step func(S, I) (S, O)) error {
	p.states = p.states[:min(common, len(p.states))]
	state := initial
	if len(p.states) > 0 {
		state = p.states[len(p.states)-1]
	}
	for i := len(p.states); i < len(p.calls); i++ {
		op := p.calls[i]
		if op.Start != 2*i+1 || op.End != 2*i+2 {
			_, err := Linearize(state, p.calls[i:], step)
			return err
		}
		next, out := step(state, op.Input)
		if out != op.Output {
			return Violation("history is not linearizable")
		}
		p.states = append(p.states, next)
		state = next
	}
	return nil
}

func linearTerminal[S comparable, I any, O comparable](plan model.Machine, initial S, step func(S, I) (S, O), reference bool) func(ModelState) error {
	pool := sync.Pool{New: func() any { return new(linearPrefix[S, I, O]) }}
	return func(state ModelState) error {
		if err := plan.Terminal(state); err != nil {
			return err
		}
		p := pool.Get().(*linearPrefix[S, I, O])
		defer pool.Put(p)
		common := plan.Operations(state, reflect.ValueOf(&p.calls).Elem(), &p.buffer)
		var err error
		if reference {
			_, err = Linearize(initial, p.calls, step)
		} else {
			err = p.check(common, initial, step)
			if err != nil {
				// Report positions in the full history, including any cached prefix.
				_, err = Linearize(initial, p.calls, step)
			}
		}
		if err != nil {
			return fmt.Errorf("%w: %+v", err, p.calls)
		}
		return nil
	}
}

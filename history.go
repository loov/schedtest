package schedtest

import (
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/internal/statekey"
)

// History records call intervals. Share one history across the actors
// of a scenario. Its zero value is ready for use.
//
// Begin, End and Operations copy values shallowly. Keep any referenced
// data immutable until all checks of the history finish. For a byte
// buffer that the caller reuses, record h.Begin(slices.Clone(buf)).
type History[Input any, Output comparable] struct {
	mu    sync.Mutex
	clock int
	calls []Operation[Input, Output]
}

// Begin records the input just before a call and returns its index.
// A history holds at most 64 calls, the most Linearize can check, and
// Begin panics on the 65th.
func (h *History[Input, Output]) Begin(input Input) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.calls) == 64 {
		panic(search.Misuse("schedtest: history exceeds 64 calls"))
	}
	h.clock++
	h.calls = append(h.calls, Operation[Input, Output]{Start: h.clock, Input: input})
	return len(h.calls) - 1
}

// End records the result of a call previously started with Begin.
func (h *History[Input, Output]) End(id int, output Output) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id < 0 || id >= len(h.calls) || h.calls[id].End != 0 {
		panic(search.Misuse("schedtest: invalid history index"))
	}
	h.clock++
	h.calls[id].End = h.clock
	h.calls[id].Output = output
}

// Operations returns a snapshot in invocation order. An unfinished
// operation has End zero.
func (h *History[Input, Output]) Operations() []Operation[Input, Output] {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

// CompileLinear checks each completed execution against a deterministic
// sequential specification. Inputs and outputs may be booleans, integers,
// strings, arrays or structs of those values with exported fields.
// Like [Compile], it requires a compiled test binary.
func CompileLinear[Reference comparable, Input any, Output comparable](initial Reference, step func(Reference, Input) (Reference, Output), setup func(*Scenario, *History[Input, Output])) (Compiled, error) {
	return ModelConfig{}.CompileLinear(initial, step, setup)
}

// CompileLinear checks a sequential specification using cfg.
func (cfg ModelConfig) CompileLinear[Reference comparable, Input any, Output comparable](initial Reference, step func(Reference, Input) (Reference, Output), setup func(*Scenario, *History[Input, Output])) (Compiled, error) {
	return cfg.compileLinear(initial, step, setup, setup, nil)
}

// CompileLinearCase supplies a fresh copy of input to each execution.
// Case follows the same restrictions as a non-pointer CompileCase input.
func CompileLinearCase[Reference comparable, Input any, Output comparable, Case any](initial Reference, step func(Reference, Input) (Reference, Output), input Case, setup func(*Scenario, *History[Input, Output], *Case)) (Compiled, error) {
	return ModelConfig{}.CompileLinearCase(initial, step, input, setup)
}

// CompileLinearCase checks a sequential specification with a fixed input using cfg.
func (cfg ModelConfig) CompileLinearCase[Reference comparable, Input any, Output comparable, Case any](initial Reference, step func(Reference, Input) (Reference, Output), input Case, setup func(*Scenario, *History[Input, Output], *Case)) (Compiled, error) {
	saved := input
	return cfg.compileLinear(initial, step, setup, func(s *Scenario, h *History[Input, Output]) {
		x := input
		setup(s, h, &x)
	}, &saved)
}

// compileLinear checks recorded calls against the same sequential
// specification during model search and native replay.
func (cfg ModelConfig) compileLinear[S comparable, I any, O comparable](initial S, step func(S, I) (S, O), source any, setup func(*Scenario, *History[I, O]), input any) (Compiled, error) {
	if step == nil {
		return Compiled{}, fmt.Errorf("schedtest: missing reference step")
	}
	terminal := func(m modelMachine, reference bool) func(ModelState) error {
		return linearTerminal(m, initial, step, reference)
	}
	m, err := cfg.compileScenario(source, &compiledCase{value: input, history: []reflect.Type{reflect.TypeFor[I](), reflect.TypeFor[O]()}, terminal: terminal}, crossCheck())
	if err != nil {
		return Compiled{}, err
	}
	check := func(calls []Operation[I, O]) error {
		_, err := Linearize(initial, calls, step)
		return historyError(err, calls)
	}
	p := managed(m)
	names := cfg.replacementNames()
	search.BindNative(&m, func(t *testing.T, f *Failure) (NativeReplay, error) {
		h := new(History[I, O])
		return nativeRunner(p, names, func(s *Scenario) { setup(s, h) }, func() error { return check(h.Operations()) })(t, f)
	})
	return Compiled(m), nil
}

// linearPrefix caches reference states after consecutive calls that cannot
// overlap. The first overlap can admit several orders.
type linearPrefix[S comparable, I any, O comparable] struct {
	previous []int64
	calls    []Operation[I, O]
	states   []S
}

// check reuses the verified prefix up to common and searches for an ordering
// from the first overlap.
func (p *linearPrefix[S, I, O]) check(common int, initial S, step func(S, I) (S, O)) error {
	p.states = p.states[:min(common, len(p.states))]
	state := initial
	if len(p.states) > 0 {
		state = p.states[len(p.states)-1]
	}
	check := statekey.NeedsCheck(reflect.TypeFor[S]())
	checkOutput := statekey.NeedsCheck(reflect.TypeFor[O]())
	if check && !statekey.Valid(state) {
		return errReferenceState
	}
	for i := len(p.states); i < len(p.calls); i++ {
		op := p.calls[i]
		if op.Start != 2*i+1 || op.End != 2*i+2 {
			_, err := Linearize(state, p.calls[i:], step)
			return err
		}
		next, out := step(state, op.Input)
		if check && !statekey.Valid(next) {
			return errReferenceState
		}
		if checkOutput && (!statekey.Comparable(out) || !statekey.Comparable(op.Output)) {
			return fmt.Errorf("schedtest: output of operation %d must be comparable", i)
		}
		if out != op.Output {
			return Violation("history is not linearizable")
		}
		p.states = append(p.states, next)
		state = next
	}
	return nil
}

// linearTerminal checks completed histories and reruns a failed prefix check
// from the start to report full call positions.
func linearTerminal[S comparable, I any, O comparable](plan modelMachine, initial S, step func(S, I) (S, O), reference bool) func(ModelState) error {
	pool := sync.Pool{New: func() any { return new(linearPrefix[S, I, O]) }}
	return func(state ModelState) error {
		if err := plan.Terminal(state); err != nil {
			return err
		}
		p := pool.Get().(*linearPrefix[S, I, O])
		defer pool.Put(p)
		common := p.decode(managed(plan), state)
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
		return historyError(err, p.calls)
	}
}

// A panic in a String method must not replace the original violation
// when either runner reports the complete history.
func historyError[I any, O comparable](err error, calls []Operation[I, O]) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %s", err, search.FormatValue("%+v", calls))
}

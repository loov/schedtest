package schedtest

import (
	"reflect"
	"sync"
	"testing"
)

type runPlan func(*testing.T, Options) Stats

var plans sync.Map

// RegisterPlan associates a generated constructor with its named scenario.
// Generated test files call it during initialization.
func RegisterPlan[Snapshot comparable](setup func(*Scenario), build func() Plan[Snapshot]) {
	key := reflect.ValueOf(setup).Pointer()
	if _, loaded := plans.LoadOrStore(key, runPlan(func(t *testing.T, o Options) Stats {
		t.Helper()
		return build().test(t, o)
	})); loaded {
		panic("schedtest: duplicate scenario plan")
	}
}

// Check explores a named or inline scenario on the generated runner when a
// plan is registered for it and on the interpreted runner otherwise.
// Unsupported operations fail the test during compilation. Use Test for
// the native runner.
func Check(t *testing.T, setup func(*Scenario), options ...Option) Stats {
	t.Helper()
	opts := searchOptions(options)
	if plan, ok := plans.Load(reflect.ValueOf(setup).Pointer()); ok {
		t.Log("schedtest: generated runner")
		return plan.(runPlan)(t, opts)
	}
	return ModelConfig{}.check(t, setup, opts)
}

// Check runs setup on the interpreted runner using cfg, even if a generated
// plan exists.
func (cfg ModelConfig) Check(t *testing.T, setup func(*Scenario), options ...Option) Stats {
	t.Helper()
	return cfg.check(t, setup, searchOptions(options))
}

// CheckCase copies input into a scenario and searches it on the
// interpreted runner.
func CheckCase[Case any](t *testing.T, input Case, setup func(*Scenario, Case), options ...Option) Stats {
	t.Helper()
	m, err := CompileCase(input, setup)
	return checkMachine(t, m, err, searchOptions(options))
}

func (cfg ModelConfig) check(t *testing.T, setup func(*Scenario), opts Options) Stats {
	t.Helper()
	m, err := cfg.Compile(setup)
	return checkMachine(t, m, err, opts)
}

func checkMachine(t *testing.T, m Machine[ModelState], err error, opts Options) Stats {
	t.Helper()
	if opts.Replay {
		t.Fatal("schedtest: native replay requires a generated plan. Use schedtest.Test for native scenarios")
	}
	if err != nil {
		t.Fatal(err)
	}
	if m.CompiledBlocks > 0 {
		t.Logf("schedtest: interpreted runner with %d compiled blocks", m.CompiledBlocks)
	} else {
		t.Log("schedtest: interpreted runner")
	}
	return m.Search(t, opts)
}

func searchOptions(options []Option) Options {
	var opts Options
	for _, option := range options {
		option(&opts)
	}
	return opts
}

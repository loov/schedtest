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
func RegisterPlan[S comparable](setup func(*Scenario), build func() Plan[S]) {
	key := reflect.ValueOf(setup).Pointer()
	if _, loaded := plans.LoadOrStore(key, runPlan(func(t *testing.T, o Options) Stats {
		t.Helper()
		return build().test(t, o)
	})); loaded {
		panic("schedtest: duplicate scenario plan")
	}
}

// Check explores a named or inline scenario using a generated plan when
// available and the source interpreter otherwise. Unsupported operations
// fail the test during compilation. Use Test for native execution.
func Check(t *testing.T, setup func(*Scenario), options ...Option) Stats {
	t.Helper()
	var opts Options
	for _, option := range options {
		option(&opts)
	}
	if plan, ok := plans.Load(reflect.ValueOf(setup).Pointer()); ok {
		t.Log("schedtest: generated plan")
		return plan.(runPlan)(t, opts)
	}
	if opts.Replay {
		t.Fatal("schedtest: native replay requires a generated plan. Use schedtest.Test for native scenarios")
	}
	m, err := ModelConfig{}.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	if m.CompiledBlocks > 0 {
		t.Logf("schedtest: copied Go scenario with %d compiled blocks", m.CompiledBlocks)
	} else {
		t.Log("schedtest: copied Go scenario")
	}
	return m.Search(t, opts)
}

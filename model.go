package schedtest

import (
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/loov/schedtest/internal/model"
)

// ModelState identifies an immutable snapshot on the interpreted runner.
type ModelState = model.State

// ModelConfig controls compilation. Its zero value uses optimized state storage.
type ModelConfig struct {
	// Goroutines bounds simultaneously running children of go statements
	// and WaitGroup.Go. Zero reserves eight slots when needed.
	Goroutines int
	// SharedMemory schedules ordinary loads and stores through pointers
	// into the modeled heap. Stack accesses stay local to the actor.
	SharedMemory bool
	// Interpret bypasses compiled blocks and cached actor transitions.
	Interpret bool
	// Reference keeps a separate full copy of every visited prefix.
	Reference bool
	// Compare checks the optimized runner against the reference on each
	// prefix. Both modes are intended for small, bounded scenarios.
	Compare bool
	// Replace maps import/path.Func or import/path.Type.Method to a
	// function in the scenario package. Its signature must match, with
	// the receiver as the first argument for a method.
	Replace map[string]string
	// Sentinels names error variables whose identity is the only modeled
	// behavior. Use package.Variable for the scenario package and the
	// full import path for dependencies.
	Sentinels []string
	// Yield replaces each named retry helper with a scheduling point.
	// Use only when its side effects are irrelevant to the test.
	Yield []string
}

// Replacement returns the source name of a package-level function for
// ModelConfig.Replace. Pass a function declared in the scenario package.
func Replacement(fn any) string {
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func || v.IsNil() {
		panic("schedtest: expected a replacement function")
	}
	name := runtime.FuncForPC(v.Pointer()).Name()
	return name[strings.LastIndexByte(name, '.')+1:]
}

// Compile prepares a scenario for repeated searches with different options.
func Compile(setup func(*Scenario)) (Machine[ModelState], error) {
	return ModelConfig{}.Compile(setup)
}

// Compile loads the source of a named or inline scenario.
func (cfg ModelConfig) Compile(setup func(*Scenario)) (Machine[ModelState], error) {
	plan, err := model.Config(cfg).Compile(setup)
	m := modelMachine(plan)
	if err == nil {
		m.native = nativeRunner(plan, cfg, setup, nil)
	}
	return m, err
}

// CompileCase builds an interpreted scenario with a fixed input value.
func CompileCase[Case any](input Case, setup func(*Scenario, Case)) (Machine[ModelState], error) {
	plan, err := model.Config{}.Compile(setup, reflect.ValueOf(input))
	m := modelMachine(plan)
	if err == nil {
		saved := reflect.ValueOf(input)
		if saved.Kind() == reflect.Pointer {
			saved = reflect.ValueOf(saved.Elem().Interface())
		}
		m.native = nativeRunner(plan, ModelConfig{}, func(s *Scenario) {
			x := input
			if reflect.TypeOf(input).Kind() == reflect.Pointer {
				copy := reflect.New(saved.Type())
				copy.Elem().Set(saved)
				x = copy.Interface().(Case)
			}
			setup(s, x)
		}, nil)
	}
	return m, err
}

var modelMachines atomic.Uint64

func modelMachine(p model.Machine) Machine[ModelState] {
	m := Machine[ModelState]{
		stateID:        func(id ModelState) uint32 { return uint32(id) },
		instance:       modelMachines.Add(1),
		CompiledBlocks: p.Blocks,
		seenOnResume:   p.Seen,
		startTogether:  p.StartTogether, startConflict: p.StartConflict,
		leave: p.Leave, storage: p.Storage,
		symmetryReason: p.Symmetry, project: p.Project,
		Offer:          p.Offer,
		Initial:        p.Initial,
		Actors:         p.Actors,
		Resume:         p.Resume,
		Check:          p.Check,
		Terminal:       p.Terminal,
		Delay:          p.Delay,
		ClockAccess:    p.ClockAccess,
		Site:           p.Site,
		StorageBytes:   p.StorageBytes,
		Changes:        p.Changes,
		History:        p.History,
		Canonical:      p.Canonical,
		Unstarted:      p.Unstarted,
		Representative: p.Representative,
		Access:         p.Access,
	}
	if p.Fork != nil {
		m.forkWalk = func(s ModelState) Machine[ModelState] { return modelMachine(p.Fork(s)) }
	}
	if p.Walk != nil {
		m = m.Interchangeable(p.First, p.Count)
		m.bindSymmetricWalk(func() Machine[ModelState] { return modelMachine(p.Walk()) })
	}
	return m
}

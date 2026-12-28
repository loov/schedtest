package schedtest

import (
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// ModelState identifies an immutable snapshot of a compiled scenario.
type ModelState uint32

// ModelMode controls how a scenario stores and checks states.
type ModelMode uint8

const (
	ModelOptimized ModelMode = iota // share storage and merge equal states
	ModelReference                  // keep a full copy of every visited prefix
	ModelCompare                    // check both implementations at every prefix
)

// ModelConfig controls compilation. Its zero value uses optimized state storage.
//
// Pools, Replace, Reject, Sentinels and Yield name package-level
// declarations as package.Name in the scenario's own package, using the
// package name such as foo or foo_test, and as import/path.Name in every
// other package. Methods add the receiver type: package.Type.Method.
type ModelConfig struct {
	// Pools maps package-level sync.Pool names to scenario functions with
	// signature func() any, or "" for a nil New. Pools start empty.
	// Declare the factories before compilation with RunTestWithVariants.
	Pools map[string]string
	// ReusePools retains the last non-nil Put for one Get. Otherwise all
	// puts are discarded. Test both policies when reuse matters.
	ReusePools bool
	// Overlay replaces existing Go files in modeled code. Relative
	// paths start at the scenario package. Every file must be loaded.
	// Declare overlays before compilation with RunTestWithVariants.
	// Outside that boundary an overlay implies Interpret and skips the
	// compiled package cache.
	// Failures report lines of the overlay, which may differ from the
	// file on disk.
	Overlay map[string][]byte
	// Goroutines bounds the children of go statements, WaitGroup.Go and
	// context.AfterFunc running at once, up to 1024. Zero reserves eight
	// slots when needed.
	Goroutines int
	// SharedMemory schedules ordinary loads and stores through pointers
	// into the modeled heap. Stack accesses stay local to the actor.
	SharedMemory bool
	// MaxCallDepth bounds nested calls per actor. Zero selects 128.
	MaxCallDepth int
	// MaxInstructions bounds instructions between scheduling points.
	// Zero selects 1,048,576.
	MaxInstructions int
	// MaxHeapWords bounds the model heap in words, up to 134,217,728.
	// Zero selects 1,048,576. The per-value and stack limits are unchanged.
	MaxHeapWords int64
	// FreshGlobals runs the scenario package's variable initializers and
	// init functions in new model storage before setup. It ignores changes
	// made by the caller. Imported packages keep their usual global rules.
	// Declare this setting before compilation with RunTestWithVariants.
	FreshGlobals bool
	// Interpret bypasses compiled blocks and cached actor transitions.
	Interpret bool
	// Use ModelReference and ModelCompare only for small, bounded scenarios.
	Mode ModelMode
	// Replace maps a function or method name to a function in the
	// scenario package. Its signature must match, with
	// the receiver as the first argument for a method. RunTestWithVariants
	// supports direct calls and known local value receivers.
	Replace map[string]string
	// Reject names direct calls that must be unreachable in this scenario.
	// Reaching one fails the search. RunTestWithVariants supports actor
	// calls whose results are discarded.
	Reject []string
	// Sentinels names error variables whose identity is the only modeled
	// behavior.
	Sentinels []string
	// Yield replaces each named retry helper with a scheduling point.
	// Use only when its side effects are irrelevant to the test.
	Yield []string
}

// Replacement returns the source name of a package-level function for
// ModelConfig.Replace. Pass a function declared in the scenario package.
// It panics for a closure, method value or generic function, which the
// interpreter cannot name.
func Replacement(fn any) string {
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func || v.IsNil() {
		panic("schedtest: expected a replacement function")
	}
	full := runtime.FuncForPC(v.Pointer()).Name()
	name := functionName(full)
	if strings.Contains(name, ".") {
		panic("schedtest: replacement must be a package-level function, not " + full)
	}
	return name
}

// functionName removes the package path from a runtime symbol. The
// runtime escapes dots in the last path element. Keep the enclosing
// function on literals so pkg.init.func1 cannot match a top-level func1.
func functionName(full string) string {
	_, name, _ := strings.Cut(full[strings.LastIndexByte(full, '/')+1:], ".")
	return name
}

// Compile prepares a scenario for repeated searches with different options.
func Compile(setup func(*Scenario)) (Machine[ModelState], error) {
	return ModelConfig{}.Compile(setup)
}

// Compile loads the source of a named or inline scenario.
func (cfg ModelConfig) Compile(setup func(*Scenario)) (Machine[ModelState], error) {
	if compiledSetup != nil {
		return compiledSetup(cfg, setup, nil)
	}
	m, err := cfg.compile(setup, nil)
	if err == nil {
		m.native = nativeRunner(m.model, cfg.replacementNames(), setup, nil)
	}
	return m, err
}

// CompileCase builds a scenario with a fixed input value.
func CompileCase[Case any](input Case, setup func(*Scenario, Case)) (Machine[ModelState], error) {
	return CompileCaseWithConfig(ModelConfig{}, input, setup)
}

// A generated constructor can name the layout of a function-local
// input, but only the caller knows its type and method set. Retain the
// original setup for native replay and copy its input after validation.
type compiledCase struct {
	history  []reflect.Type
	terminal terminalCheck
	value    any
	native   func(string) func(*Scenario)
}

// CompileCaseWithConfig applies cfg when compiling a fixed input. Each
// native run gets a shallow copy of a pointer input. Data it references
// is shared between runs.
func CompileCaseWithConfig[Case any](cfg ModelConfig, input Case, setup func(*Scenario, Case)) (Machine[ModelState], error) {
	if compiledSetup != nil {
		return compiledSetup(cfg, setup, &compiledCase{
			value: input,
			native: func(invariant string) func(*Scenario) {
				return nativeCaseSetup(setup, copyCase(input), invariant)
			},
		})
	}
	saved := copyCase(input)
	m, err := cfg.compile(setup, saved)
	if err == nil {
		var invariant string
		if m.model.invariant != nil {
			invariant = m.model.checkSites[0]
		}
		m.native = nativeRunner(m.model, cfg.replacementNames(), nativeCaseSetup(setup, saved, invariant), nil)
	}
	return m, err
}

func nativeCaseSetup[Case any](setup func(*Scenario, Case), saved Case, invariant string) func(*Scenario) {
	return func(s *Scenario) {
		x := copyCase(saved)
		if invariant != "" {
			inv := any(x).(interface{ Invariant() bool })
			s.Check = func() error {
				if !inv.Invariant() {
					return Violation(invariant)
				}
				return nil
			}
		}
		setup(s, x)
	}
}

// copyCase keeps the model's reference input separate from the caller
// and from each native execution.
func copyCase[T any](input T) T {
	v := reflect.ValueOf(input)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return input
	}
	fresh := reflect.New(v.Elem().Type())
	fresh.Elem().Set(v.Elem())
	return fresh.Convert(v.Type()).Interface().(T)
}

var modelMachines atomic.Uint64

// newModelMachine gives each machine a distinct identity for checkpoints.
func newModelMachine(actors int) Machine[ModelState] {
	return Machine[ModelState]{
		Actors:   actors,
		stateID:  func(id ModelState) uint32 { return uint32(id) },
		instance: modelMachines.Add(1),
	}
}

// Lanes declares a slice indexed by interchangeable actors in a copied
// scenario. Actor first+i owns data[i]. A captured index of a named
// int type can start at zero or first. Reserve that type for the
// actor's own index. Call once per parallel slice.
//
// Permuting these actors and their data must preserve every check. An
// actor may use its index to select its own element, as in data[id] or
// data[id:id+1:id+1], or that of the other actor of two, as in data[1-id].
// It may skip its own element in a loop over all of data. Symmetry is
// unavailable if it does something else with the index, such as checking
// id == 0, subscripting another slice, slicing data[id:], changing it or
// passing it to code that the model cannot follow. Explain names the line.
// The same goes for Actor.Index.
func Lanes[Elem any](s *Scenario, first int, data []Elem) {}

// InferLanes declares count interchangeable actors starting at first.
// Each must run the same closure and index each captured slice directly
// by its own zero-based loop variable. Checks and other actors must
// preserve the symmetry. For slices in struct fields, slices indexed in
// called functions or an index that starts at first, use Lanes.
func InferLanes(s *Scenario, first, count int) {}

// Scratch marks the current elements of data as temporary during setup.
// Each step must overwrite an element before reading it, including
// through aliases. The interpreter discards the contents between steps.
func Scratch[Elem any](s *Scenario, data []Elem) {}

// Both runs the same setup in separately selectable native and model
// subtests. The model subtest runs compiled SSA inside RunTest and
// uses the interpreter outside it.
// Use scenarios with the same clock assumptions in both runners.
func Both(t *testing.T, setup func(*Scenario)) {
	t.Helper()
	t.Run("native", func(t *testing.T) { Test(t, setup, Options{}) })
	t.Run("model", func(t *testing.T) { ModelConfig{}.Check(t, setup, Options{}) })
}

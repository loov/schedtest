package search

import "sync/atomic"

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
// Declare Overlay, Replace, Reject, Yield, Sentinels, FreshGlobals and Pools
// with [RunWithVariants] before selecting a config inside the callback.
//
// Pools, Replace, Reject, Sentinels and Yield name package-level
// declarations as package.Name in the scenario's own package, using the
// package name such as foo or foo_test, and as import/path.Name in every
// other package. Methods add the receiver type: package.Type.Method.
type ModelConfig = struct {
	// Pools maps package-level sync.Pool names to scenario functions with
	// signature func() any, or "" for a nil New. Pools start empty.
	// Declare the factories before compilation with RunWithVariants.
	Pools map[string]string
	// ReusePools retains the last non-nil Put for one Get. Otherwise all
	// puts are discarded. Test both policies when reuse matters.
	ReusePools bool
	// Overlay replaces existing Go files in modeled code. Relative
	// paths start at the scenario package. Every file must be loaded.
	// Declare overlays before compilation with RunWithVariants.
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
	// Declare this setting before compilation with RunWithVariants.
	FreshGlobals bool
	// Use ModelReference and ModelCompare only for small, bounded scenarios.
	Mode ModelMode
	// Replace maps a function or method name to a function in the
	// scenario package. Its signature must match, with
	// the receiver as the first argument for a method. RunWithVariants
	// supports direct calls and known local value receivers.
	Replace map[string]string
	// Reject names direct calls that must be unreachable in this scenario.
	// Reaching one fails the search. RunWithVariants supports actor
	// calls whose results are discarded.
	Reject []string
	// Sentinels names error variables whose identity is the only modeled
	// behavior.
	Sentinels []string
	// Yield replaces each named retry helper with a scheduling point.
	// Use only when its side effects are irrelevant to the test.
	Yield []string
}

var modelMachines atomic.Uint64

// NewModelMachine gives each machine a distinct identity for checkpoints.
func NewModelMachine(actors int) Machine[ModelState] {
	return Machine[ModelState]{
		Actors: actors,
		bind: Bindings[ModelState]{
			StateID:  func(id ModelState) uint32 { return uint32(id) },
			instance: modelMachines.Add(1),
		},
	}
}

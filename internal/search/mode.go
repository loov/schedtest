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

package search

import modelruntime "github.com/loov/schedtest/internal/runtime"

type limitation = modelruntime.Limitation

// Managed provides the operations that require access to a managed heap.
// Ordinary machines and generated typed snapshots leave it nil.
type Managed interface {
	SharedMemory() bool
	Reference() bool
	Indexed() bool
	Asymmetry() string
	RecordAsymmetry(string)
	SwapVariants(ModelState, ModelState, int, int, int) []int
	Logged(any, func([]Event) []WaitEdge) bool
	Labels() ([]string, map[int]bool)
	Predicate(string) (func(ModelState) bool, bool)
	NamedVariant(ModelState, int, string) (int, bool, error)
	SelectChild(ModelState, ActorSelector) (int, *Choice, error)
}

// ManagedOf returns the heap operations of a compiled scenario, if any.
func ManagedOf(m Machine[ModelState]) Managed { return m.bind.Managed }

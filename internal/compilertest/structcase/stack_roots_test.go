package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func addDepth(a *schedtest.Actor, n int, p *int) int {
	if n == 0 {
		a.Step("leaf")
		return 0
	}
	x := addDepth(a, n-1, p)
	*p += n
	a.Step("wrote")
	return x + n
}

// Each writer publishes at the same allocation site. The second
// publication moves the first writer's array while its two callers
// and the actor's original view still refer to the second element.
func StackRoots(s *schedtest.Scenario) {
	data := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		saved := []int{1, 7 + a.Index()}
		data = saved
		view := saved[1:]
		sum := addDepth(a, 2, &saved[1])
		if sum != 3 || view[0] != 10+a.Index() {
			panic("lost recursive alias")
		}
	})
	s.Invariant(func() bool { return data[0] == 1 })
}

func swapElements(a *schedtest.Actor, n int, p, q *int) int {
	if n == 0 {
		a.Step("leaf")
		return 0
	}
	x := swapElements(a, n-1, q, p)
	*p += n
	*q += 2 * n
	a.Step("wrote")
	return x + n
}

// The two pointers share an allocation but the offsets change places
// at each call. Every return must restore both original offsets.
func StackSwapRoots(s *schedtest.Scenario) {
	data := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		saved := []int{1, 7 + a.Index()}
		data = saved
		sum := swapElements(a, 2, &saved[1], &saved[0])
		if sum != 3 || saved[0] != 6 || saved[1] != 11+a.Index() {
			panic("wrong recursive offsets")
		}
	})
	s.Invariant(func() bool { return data[0] >= 1 })
}

// A pause before the guard must still run once at the last depth.
func enterDepth(a *schedtest.Actor, n int, p *int) int {
	a.Step("enter")
	if n == 0 {
		return 0
	}
	x := enterDepth(a, n-1, p)
	*p += n
	return x + n
}

func StackRootPrefix(s *schedtest.Scenario) {
	data := []int{1, 7}
	s.Go("caller", func(a *schedtest.Actor) {
		if enterDepth(a, 2, &data[1]) != 3 || data[1] != 10 {
			panic("wrong recursive prefix")
		}
	})
}

// Only p is dereferenced. At odd depths it points into the other array.
func writeDepth(a *schedtest.Actor, n int, p, q *int) int {
	if n == 0 {
		a.Step("leaf")
		return 0
	}
	*p += n
	a.Step("push")
	x := writeDepth(a, n-1, q, p)
	*p += 2 * n
	a.Step("wrote")
	return x + n
}

func StackFixedRoots(s *schedtest.Scenario) {
	var left, right [2]int
	s.Go("caller", func(a *schedtest.Actor) {
		writeDepth(a, 2, &left[1], &right[0])
	})
	s.Go("left", func(*schedtest.Actor) { left[1] += 10 })
	s.Go("right", func(*schedtest.Actor) { right[0] += 10 })
}

func TestStackRootsSharedMemory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*schedtest.Scenario)
		pause string
	}{
		{"StackRoots", StackRoots, "wrote"},
		{"StackSwapRoots", StackSwapRoots, "wrote"},
		{"StackLastOwner", StackLastOwner, "leaf"},
		{"StackRootPrefix", StackRootPrefix, ""},
		{"StackFixedRoots", StackFixedRoots, ""},
		{"StackPrivate", StackPrivate, ""},
		{"StackMixed", StackMixed, "wrote"},
		{"StackResult", StackResult, "returned"},
		{"StackCallers", StackCallers, ""},
		{"StackZeroFirst", StackZeroFirst, ""},
		{"StackZeroSecond", StackZeroSecond, ""},
		{"StackPrivateCallers", StackPrivateCallers, ""},
		{"StackPointerCallers", StackPointerCallers, "done"},
		{"StackChoice", StackChoice, ""},
		{"Trees", Trees, ""},
		{"DeepTree", DeepTree, ""},
		{"StackTreeChoice", StackTreeChoice, ""},
		{"StackTreeRoots", StackTreeRoots, "returned"},
		{"StackTreePrivate", StackTreePrivate, ""},
		{"StackConsumedChoice", StackConsumedChoice, ""},
		{"StackTupleCallers", StackTupleCallers, "returned"},
		{"StackDiscardTuple", StackDiscardTuple, ""},
		{"SilentTree", SilentTree, ""},
		{"SilentRoot", SilentRoot, ""},
		{"MixedExitDepths", MixedExitDepths, ""},
		{"ChosenExit", ChosenExit, ""},
		{"DeepTreeRoots", DeepTreeRoots, ""},
		{"ForwardTreeRoot", ForwardTreeRoot, ""},
		{"PointerDepth", PointerDepth, ""},
		{"PointerResults", PointerResults, ""},
		{"DeferredPair", DeferredPair, ""},
		{"DeferredReceive", DeferredReceive, ""},
		{"DeferredElement", DeferredElement, "returned"},
		{"ViewCallbacks", ViewCallbacks, "append"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			run := func(verify bool) {
				t.Helper()
				for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
					if got, err := m.Explore(schedtest.Options{Reduction: r, Verify: verify && r != schedtest.ReductionNone}); err != nil || !got.Complete {
						t.Fatal(r, got, err)
					}
				}
			}
			if tc.pause != "" {
				// SharedMemory gives StackSwapRoots over two billion
				// schedules. Explore the full graph with state merging,
				// then verify every interleaving of the remaining writes
				// with both writers parked after the second publication.
				run(false)
				for id := range m.Actors {
					for {
						label, n := m.Offer(m.Initial, id)
						if label == tc.pause && n > 0 {
							break
						}
						if n != 1 {
							t.Fatal(id, label, n)
						}
						m.Initial = m.Resume(m.Initial, schedtest.Choice{Actor: id, Label: label})
					}
				}
			}
			run(true)
		})
	}
}

func readDepth(a *schedtest.Actor, n int, p, q *int) int {
	if n == 0 {
		a.Step("leaf")
		return *p
	}
	x := readDepth(a, n-1, q, q)
	*p += n
	return x + *p
}

// Only the outermost saved p still reaches the first writer's
// allocation after the second publication. The same parameter points
// into the fixed array in every other frame, including the leaf.
func StackLastOwner(s *schedtest.Scenario) {
	var fixed [2]int
	data := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		saved := []int{1, 7 + a.Index()}
		data = saved
		if readDepth(a, 2, &saved[1], &fixed[a.Index()]) != 10+a.Index() {
			panic("lost last owner")
		}
	})
	s.Invariant(func() bool { return data[0] == 1 })
}

// A writer can return through recovery. Its last publication must
// survive when the scheduler drops the actor's stack.
func PublishRecover(s *schedtest.Scenario) {
	data := []int{1}
	s.Go("writer", func(a *schedtest.Actor) {
		defer func() { recover() }()
		data = []int{2}
		a.Step("published")
		panic(1)
	})
	s.Invariant(func() bool { return data[0] != 0 })
}

// The same exit can pause after recovery in an earlier deferred call.
func PublishCleanup(s *schedtest.Scenario) {
	data := []int{1}
	s.Go("writer", func(a *schedtest.Actor) {
		defer func() { a.Step("cleanup") }()
		defer func() { recover() }()
		data = []int{2}
		panic(1)
	})
	s.Invariant(func() bool { return data[0] != 0 })
}

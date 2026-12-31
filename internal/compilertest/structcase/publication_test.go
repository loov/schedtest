package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

// The backing starts in an actor. After the helper returns, only the
// shared pointer keeps it alive. The other actor can replace the pointer
// between publication and the read.
func PublishReturned(s *schedtest.Scenario) {
	seed := []int{0}
	current := &seed[0]
	s.Group("writer", 2, func(a *schedtest.Actor) {
		data := []int{1, 7 + a.Index()}
		current = reveal(pausedElement(a, data))
		a.Step("published")
		if value := *current; value != 7 && value != 8 {
			panic("lost published pointer")
		}
	})
}

// A pointer array can retain either of two local backings selected by a
// helper's return edge. Both aliases must still work after collection.
func PublishTuple(s *schedtest.Scenario) {
	var sink [1]*int
	s.Go("writer", func(a *schedtest.Actor) {
		left, right := []int{1, 7}, []int{2}
		p, index := chooseElement(a, &left[1], &right[0])
		alias := func(v *int) *int { return reveal(v) }
		sink[0] = alias(p)
		for range 2 {
			a.Step("published")
			*sink[0]++
		}
		if *p != 9-5*index || left[1] != 9-2*index || right[0] != 2+2*index {
			panic("wrong published alias")
		}
	})
}

// The helper only borrows a pointer to the caller's local.
func PublishScalar(s *schedtest.Scenario) {
	var sink [1]*int
	s.Go("writer", func(a *schedtest.Actor) {
		local := 1
		sink[0] = reveal(&local)
		a.Step("published")
		*sink[0]++
		if local != 2 {
			panic("lost published scalar")
		}
	})
}

func TestPublishedElements(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, setup := range []func(*schedtest.Scenario){PublishReturned, PublishTuple} {
			schedtest.Check(t, setup, schedtest.Options{Compact: true, Audit: true})
		}
	})
}

func TestPublishedShared(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){
		PublishReturned, PublishTuple, FreshCells, CellPair, PublishCell,
		PublishScalar, PublishBorrow, BorrowCell, SetupGetter, MixedBorrow, PointerResult,
		CounterPair,
	} {
		m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			if got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone}); err != nil || !got.Complete {
				t.Fatal(r, got, err)
			}
		}
	}
}

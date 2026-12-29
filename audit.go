package schedtest

import (
	"fmt"
	"hash/maphash"
	"slices"
	"sync"
)

// Profile counts work during native searches, including probes after
// Nudge. Bytes counts snapshot bytes before hashing, excluding the contents
// of nested frames and fragments. Use a new Profile for each search.
type Profile struct {
	Setups    int // runs started, each restarting the test from the beginning
	Replayed  int // steps re-executed to reach the start of a new branch
	Checks    int // calls to the Scheduler.Check invariant
	Snapshots int // states encoded for the visited table or audit
	Bytes     int // total encoded snapshot bytes
}

// encoding holds the digest policy and exact snapshot IDs shared across one
// search.
type encoding struct {
	ids     *exactIDs
	audit   bool
	profile *Profile
}

// exactIDs numbers distinct snapshots. Actors that run at the same time in
// Actor.Enter share it, so a mutex protects the map.
type exactIDs struct {
	mu  sync.Mutex
	ids map[string]uint64
}

// digest hashes the encoded bytes or assigns distinct byte strings distinct
// IDs in exact mode.
func (s *State) digest() uint64 {
	if s.ids == nil {
		return maphash.Bytes(seed, s.buf)
	}
	t := s.ids
	t.mu.Lock()
	defer t.mu.Unlock()
	if id := t.ids[string(s.buf)]; id != 0 {
		return id
	}
	id := uint64(len(t.ids)) + 1
	t.ids[string(s.buf)] = id
	return id
}

// edgeKey identifies a transition by its starting state and selected variant.
type edgeKey struct {
	from   uint64
	choice Choice
}

// Keep the most recent run. When it also saw the earlier result, one
// schedule suffices to show the inconsistency.
type observation[T any] struct {
	run   int
	value T
}

func (old observation[T]) mismatch(run int, err error) error {
	if run != old.run {
		return crossRunError{err}
	}
	return err
}

type observations struct {
	offers map[uint64]observation[[]alternative]
	edges  map[edgeKey]observation[uint64]
}

// observe checks that each visit to id offers the same choices in the same
// order.
func (o *observations) observe(run int, id uint64, a []alternative) error {
	old, ok := o.offers[id]
	if !ok {
		old.value = slices.Clone(a)
	} else if !slices.Equal(old.value, a) {
		return old.mismatch(run, fmt.Errorf("schedtest: inconsistent choices for state %d: %v and %v", id, old.value, a))
	}
	old.run = run
	o.offers[id] = old
	return nil
}

// transition reports a state encoding that gives one choice two different
// successors.
func (o *observations) transition(run int, from uint64, c Choice, to uint64) error {
	k := edgeKey{from, c}
	if old, ok := o.edges[k]; ok && old.value != to {
		return old.mismatch(run, fmt.Errorf("schedtest: inconsistent successor from state %d via %v: %d and %d, check Scheduler.State", from, c, old.value, to))
	}
	o.edges[k] = observation[uint64]{run, to}
	return nil
}

package schedtest

import (
	"fmt"
	"hash/maphash"
	"slices"
)

// Profile counts work during goroutine searches, including probes after
// Nudge. Bytes counts snapshot bytes before hashing, excluding the contents
// of nested frames and fragments. Use a new Profile for each search.
type Profile struct {
	Setups, Replayed, Checks, Snapshots, Bytes int
}

// Exact compares snapshot bytes, including tracked frames and fragments.
// Run.State must still describe everything that can affect later steps.
func Exact(o *Options) { o.Exact = true }

// Audit checks that equal goroutine snapshots offer the same choices and
// lead to the same successors. Use a finite model because this disables
// pruning. In compact mode, Audit checks the undo log against copied steps.
func Audit(o *Options) { o.Audit = true }

type encoding struct {
	ids     map[string]uint64
	audit   bool
	profile *Profile
}

func (s *State) digest() uint64 {
	if s.ids == nil {
		return maphash.Bytes(seed, s.buf)
	}
	if id := s.ids[string(s.buf)]; id != 0 {
		return id
	}
	id := uint64(len(s.ids)) + 1
	s.ids[string(s.buf)] = id
	return id
}

type edgeKey struct {
	from   uint64
	choice Choice
}

type observations struct {
	offers map[uint64][]alternative
	edges  map[edgeKey]uint64
}

func (o *observations) observe(id uint64, a []alternative) error {
	if old, ok := o.offers[id]; ok {
		if !slices.Equal(old, a) {
			return fmt.Errorf("schedtest: inconsistent choices for state %d: %v and %v", id, old, a)
		}
	} else {
		o.offers[id] = slices.Clone(a)
	}
	return nil
}

func (o *observations) transition(from uint64, c Choice, to uint64) error {
	k := edgeKey{from, c}
	if old, ok := o.edges[k]; ok && old != to {
		return fmt.Errorf("schedtest: inconsistent successor from state %d via %v: %d and %d, check Run.State", from, c, old, to)
	}
	o.edges[k] = to
	return nil
}

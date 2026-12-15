package schedtest

import (
	"fmt"
	"hash/maphash"
	"math/bits"
	"slices"
)

// Compact updates the current state in place and undoes each change on
// backtracking. It requires a serial search and a Mutation.
func Compact(o *Options) { o.Compact = true }

// Mutation describes a generated reversible transition. Bind registers
// world fields in access-bit order followed by frames in actor order.
// Apply may change only the selected frame and declared write set.
type Mutation[S comparable] struct {
	Bind   func(*Journal, *S)
	Offer  func(*S, int) (string, int)
	Access func(*S, int) Access
	Apply  func(*S, Choice)
}

// Journal owns the immutable values and undo stack for one traversal.
type Journal struct {
	parts   []part
	ids     []uint32
	hash    uint64
	undo    []change
	heads   map[uint64]int
	entries []uint32
	links   []int
}

type part struct {
	intern  func() uint32
	restore func(uint32)
}

type change struct {
	index int
	old   uint32
}

// TrackPart assigns a local ID to each distinct value of *ptr. The journal
// uses these IDs to restore previous values.
func TrackPart[T comparable](j *Journal, ptr *T) {
	ids := map[T]uint32{}
	var values []T
	p := part{intern: func() uint32 {
		if id, ok := ids[*ptr]; ok {
			return id
		}
		if uint64(len(values)) >= 1<<32 {
			panic("schedtest: compact part exhausted")
		}
		id := uint32(len(values))
		ids[*ptr] = id
		values = append(values, *ptr)
		return id
	}, restore: func(id uint32) { *ptr = values[id] }}
	j.parts = append(j.parts, p)
	j.ids = append(j.ids, p.intern())
}

// The hash selects a bucket. Compare all component IDs to resolve
// collisions. Each component starts at ID zero.
func (j *Journal) set(i int, id uint32) {
	old := j.ids[i]
	if old == id {
		return
	}
	salt := uint64(i) << 32
	j.hash ^= maphash.Comparable(seed, salt|uint64(old)) ^ maphash.Comparable(seed, salt|uint64(id))
	j.ids[i] = id
}

func (j *Journal) update(i int) {
	id := j.parts[i].intern()
	if old := j.ids[i]; old != id {
		j.undo = append(j.undo, change{i, old})
		j.set(i, id)
	}
}

func (j *Journal) rollback(mark int) {
	for len(j.undo) > mark {
		n := len(j.undo) - 1
		c := j.undo[n]
		j.undo = j.undo[:n]
		j.parts[c.index].restore(c.old)
		j.set(c.index, c.old)
	}
}

func (j *Journal) known() bool {
	head := j.heads[j.hash]
	for pos := head; pos != 0; pos = j.links[pos-1] {
		end := pos * len(j.ids)
		if slices.Equal(j.ids, j.entries[end-len(j.ids):end]) {
			return true
		}
	}
	j.links = append(j.links, head)
	j.entries = append(j.entries, j.ids...)
	j.heads[j.hash] = len(j.links)
	return false
}

func (x *traversal[S]) compact() (err error) {
	defer catchPanic(&err)
	state := x.machine.Initial
	j := Journal{heads: make(map[uint64]int, x.opts.ExpectedStates)}
	x.machine.Mutation.Bind(&j, &state)
	x.stats.Complete, err = x.mutate(&state, &j)
	x.stats.States = len(j.links)
	return err
}

func (x *traversal[S]) mutate(s *S, j *Journal) (bool, error) {
	m := &x.machine
	ops := m.Mutation
	fields := len(j.ids) - m.Actors
	leaf := true
	for id := range m.Actors {
		label, n := ops.Offer(s, id)
		if n < 0 {
			return false, fmt.Errorf("negative variant count for actor %d", id)
		}
		for v := range n {
			leaf = false
			if x.opts.MaxRuns > 0 && x.stats.Runs >= x.opts.MaxRuns {
				return false, nil
			}
			if len(x.path) >= x.opts.MaxSteps {
				return false, fmt.Errorf("path longer than %d steps", x.opts.MaxSteps)
			}
			c := Choice{Actor: id, Label: label, Variant: v}
			x.path = append(x.path, c)
			x.stats.Steps++
			mark := len(j.undo)
			a := ops.Access(s, id)
			ops.Apply(s, c)
			if m.Check != nil {
				if err := m.Check(*s); err != nil {
					return false, err
				}
			}
			if a.Unknown {
				for i := range fields {
					j.update(i)
				}
			} else {
				for mask := a.Write; mask != 0; mask &= mask - 1 {
					j.update(bits.TrailingZeros64(mask))
				}
			}
			j.update(fields + id)
			if j.known() {
				x.finish()
			} else if ok, err := x.mutate(s, j); !ok || err != nil {
				return false, err
			}
			j.rollback(mark)
			x.path = x.path[:len(x.path)-1]
		}
	}
	if leaf {
		if m.Terminal != nil {
			if err := m.Terminal(*s); err != nil {
				return false, err
			}
		}
		x.finish()
	}
	return true, nil
}

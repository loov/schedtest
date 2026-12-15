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
	Bind         func(*Journal, *S)
	Offer        func(*S, int) (string, int)
	Access       func(*S, int) Access
	Apply        func(*S, Choice)
	ApplyTracked func(*S, Choice, *Journal)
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
	touch   func(int)
	refresh func() uint32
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
	var d dictionary[T]
	p := part{intern: func() uint32 { return d.intern(*ptr) }, restore: func(id uint32) { *ptr = d.values[id] }}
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
	p := j.parts[i]
	get := p.refresh
	if get == nil {
		get = p.intern
	}
	id := get()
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

// Recompute the hash without trusting the write set. The initial value of
// each part has ID zero.
func (j *Journal) audit() error {
	var sum uint64
	for i, p := range j.parts {
		id := p.intern()
		if id != j.ids[i] {
			return fmt.Errorf("schedtest: undeclared write to part %d", i)
		}
		salt := uint64(i) << 32
		sum ^= maphash.Comparable(seed, salt) ^ maphash.Comparable(seed, salt|uint64(id))
	}
	if sum != j.hash {
		return fmt.Errorf("schedtest: incremental hash disagrees with full hash")
	}
	return nil
}

// Undo the temporary permutation after lookup so the replay path keeps the
// original actor IDs.
func (x *traversal[S]) canonicalKey(s *S, j *Journal) bool {
	mark := len(j.undo)
	*s = x.machine.Canonical(*s)
	for i := range j.parts {
		j.update(i)
	}
	known := j.known()
	j.rollback(mark)
	return known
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
	x.views = x.machine.observers()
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
	for id := 0; id <= m.Actors; id++ {
		var c Choice
		var n int
		if id == m.Actors {
			if x.views.Delay == nil {
				break
			}
			c.Actor = -1
			c.Delay = x.views.Delay(s)
			if c.Delay <= 0 {
				break
			}
			n = 1
		} else {
			if x.opts.Symmetry && x.views.Representative != nil && !x.views.Representative(s, id) {
				continue
			}
			c.Actor = id
			c.Label, n = ops.Offer(s, id)
			if x.opts.Audit {
				if name, count := m.Offer(*s, id); name != c.Label || count != n {
					return false, fmt.Errorf("schedtest: compact offer for actor %d is %q/%d, expected %q/%d", id, c.Label, n, name, count)
				}
			}
		}
		if n < 0 {
			return false, fmt.Errorf("negative variant count for actor %d", id)
		}
		for v := range n {
			leaf = false
			if x.expired() || x.opts.MaxRuns > 0 && x.stats.Runs >= x.opts.MaxRuns {
				return false, nil
			}
			if len(x.path) >= x.opts.MaxSteps {
				return false, fmt.Errorf("path longer than %d steps", x.opts.MaxSteps)
			}
			c.Variant = v
			x.path = append(x.path, c)
			x.stats.Steps++
			mark := len(j.undo)
			a := Access{Unknown: true}
			if c.Actor >= 0 {
				a = ops.Access(s, id)
			}
			var before *S
			if x.opts.Audit {
				before = new(S)
				*before = *s
			}
			if ops.ApplyTracked != nil {
				ops.ApplyTracked(s, c, j)
			} else {
				ops.Apply(s, c)
			}
			if before != nil && m.Resume(*before, c) != *s {
				return false, fmt.Errorf("schedtest: mutation differs from Resume")
			}
			if x.views.Check != nil {
				if err := x.views.Check(s); err != nil {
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
			if c.Actor >= 0 {
				j.update(fields + id)
			}
			if before != nil {
				if err := j.audit(); err != nil {
					return false, err
				}
			}
			var known bool
			if x.opts.Symmetry {
				known = x.canonicalKey(s, j)
			} else {
				known = j.known()
			}
			if known {
				x.finish()
			} else if ok, err := x.mutate(s, j); !ok || err != nil {
				return false, err
			}
			j.rollback(mark)
			if before != nil {
				if *s != *before {
					return false, fmt.Errorf("schedtest: rollback did not restore the state")
				}
				if err := j.audit(); err != nil {
					return false, err
				}
			}
			x.path = x.path[:len(x.path)-1]
		}
	}
	if leaf {
		if x.views.Terminal != nil {
			if err := x.views.Terminal(s); err != nil {
				return false, err
			}
		}
		x.finish()
	}
	return true, nil
}

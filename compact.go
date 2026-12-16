package schedtest

import (
	"fmt"
	"hash/maphash"
	"math/bits"
)

// Compact updates the current state in place and undoes each change on
// backtracking. It requires a serial search and a Mutation.
func Compact(o *Options) { o.Compact = true }

// Mutation describes a generated reversible transition. Bind registers
// world fields in access-bit order followed by frames in actor order.
// Apply may change only the selected frame and declared write set.
type Mutation[Snapshot comparable] struct {
	Bind         func(*Journal, *Snapshot)
	Offer        func(*Snapshot, int) (string, int)
	Access       func(*Snapshot, int) Access
	Apply        func(*Snapshot, Choice)
	ApplyTracked func(*Snapshot, Choice, *Journal)
	// WritePercent estimates the percentage of shared fields written per
	// step. Auto uses this hint only for cost estimates. Zero omits it.
	WritePercent int
}

// Journal owns the immutable values and undo stack for one traversal.
type Journal struct {
	parts []part
	ids   []uint32
	hash  uint64
	undo  []change
	seen  visited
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
func TrackPart[Value comparable](j *Journal, ptr *Value) {
	var d dictionary[Value]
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
	known := j.seen.known(j.hash, j.ids)
	j.rollback(mark)
	return known
}

func (x *traversal[S]) compact() (err error) {
	defer catchPanic(&err)
	x.views = x.machine.observers()
	state := x.machine.Initial
	var j Journal
	x.machine.Mutation.Bind(&j, &state)
	j.seen.reserve(x.opts.ExpectedStates, len(j.ids))
	x.stats.Complete, err = x.mutate(&state, &j)
	x.stats.States = j.seen.count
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
			if a.Unknown || a.Probe {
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
				known = j.seen.known(j.hash, j.ids)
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

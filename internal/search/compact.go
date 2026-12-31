package search

import (
	"fmt"
	"hash/maphash"
	"math/bits"
	"reflect"
	"slices"

	"github.com/loov/schedtest/internal/search/visited"
)

// Mutation describes a generated reversible transition for Options.Compact.
//
// Bind registers parts with TrackPart, TrackArray or TrackLane. Register
// the shared parts, world fields in access-bit order followed by any timer
// fields, then exactly one part per actor frame in actor order. Bit i of
// Access.Write names shared part i. Parts past bit 63 are refreshed after
// every step. Offer and Access must agree with the Machine's Offer and
// Access. Apply, or ApplyTracked when set, must produce the same state as
// Resume. Each step may change its declared write set and the selected
// actor's frame. Unknown or Probe access refreshes every shared part.
// Delay steps call Apply with Actor -1 and refresh every shared part.
// SharedFrames allows any step to update other actors' frames too.
//
// Options.Audit compares each step with Resume and recomputes every part.
// A mismatch is reported as an error that names the path, not as a
// Failure, because replay runs Resume rather than the mutation.
type Mutation[Snapshot comparable] struct {
	Bind         func(*Journal, *Snapshot)
	Offer        func(*Snapshot, int) (string, int)
	Access       func(*Snapshot, int) Access
	Apply        func(*Snapshot, Choice)
	ApplyTracked func(*Snapshot, Choice, *Journal)
	// SharedFrames refreshes every frame after each transition. Use it
	// when moving shared storage can rewrite suspended actors' pointers.
	SharedFrames bool
	// WritePercent estimates the percentage of shared fields written per
	// step. Auto uses this hint only for cost estimates. Zero omits it.
	WritePercent int
}

// A failed reservation or plan check has no replayable schedule.
func PlanIssue(err error) bool {
	return Has[*PlanError](err) || Wraps(err, ErrPanicComparison) || Wraps(err, visited.ErrCapacity)
}

// planError reports a Mutation that disagrees with its Machine. Explore
// returns it as is, since replaying the path would not run the mutation.
type PlanError struct {
	path []Choice
	msg  string
}

func (e *PlanError) Error() string {
	return fmt.Sprintf("schedtest: compact plan bug after steps %s: %s", Schedule(e.path), e.msg)
}

// planBug records the current path with a Mutation mismatch.
func (x *traversal[S]) planBug(format string, args ...any) error {
	return &PlanError{path: slices.Clone(x.path), msg: fmt.Sprintf(format, args...)}
}

// Journal owns the immutable values and undo stack for one traversal.
type Journal struct {
	parts     []part
	ids       []uint32
	hash      uint64
	undo      []change
	seen      visited.Rows
	comparing bool // running the reference after a successful compact operation
}

// part binds one field or frame to its journal entries and optional index
// tracking.
type part struct {
	touch   func(int)
	refresh func() uint32
	intern  func() uint32
	restore func(uint32)
}

// change records the component ID to restore when undoing a step.
type change struct {
	index int
	old   uint32
}

// TrackPart assigns a local ID to each distinct value of *ptr. The journal
// uses these IDs to restore previous values. Value must not hold floats
// or interfaces, which can be unequal to themselves.
func TrackPart[Value comparable](j *Journal, ptr *Value) {
	checkSelfEqual(reflect.TypeFor[Value]())
	var d dictionary[Value]
	j.bind(part{intern: func() uint32 { return d.intern(*ptr) }, restore: func(id uint32) { *ptr = d.values[id] }})
}

// TrackLane registers an actor's frame and its private array element as
// one part. Only that actor may access the element during a step. Both
// values must meet the same requirements as TrackPart.
func TrackLane[Frame, Elem comparable](j *Journal, frame *Frame, elem *Elem) {
	type lane struct {
		frame Frame
		elem  Elem
	}
	checkSelfEqual(reflect.TypeFor[lane]())
	var d dictionary[lane]
	j.bind(part{
		intern: func() uint32 { return d.intern(lane{*frame, *elem}) },
		restore: func(id uint32) {
			v := d.values[id]
			*frame, *elem = v.frame, v.elem
		},
	})
}

func (j *Journal) bind(p part) {
	j.parts = append(j.parts, p)
	j.ids = append(j.ids, p.intern())
}

// set replaces one component ID and adjusts its contribution to the hash.
// Lookups compare all IDs to resolve collisions.
func (j *Journal) set(i int, id uint32) {
	old := j.ids[i]
	if old == id {
		return
	}
	salt := uint64(i) << 32
	j.hash ^= maphash.Comparable(Seed, salt|uint64(old)) ^ maphash.Comparable(Seed, salt|uint64(id))
	j.ids[i] = id
}

// update logs the old ID only if the component changed.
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

// updateStep refreshes the declared shared writes and affected frames.
func (j *Journal) updateStep(a Access, c Choice, fields int, sharedFrames bool) {
	if a.Unknown || a.Probe {
		for i := range fields {
			j.update(i)
		}
	} else {
		for mask := a.Write; mask != 0; mask &= mask - 1 {
			j.update(bits.TrailingZeros64(mask))
		}
		// A mask cannot name these parts.
		for i := 64; i < fields; i++ {
			j.update(i)
		}
	}
	if sharedFrames {
		for i := fields; i < len(j.ids); i++ {
			j.update(i)
		}
	} else if c.Actor >= 0 {
		j.update(fields + c.Actor)
	}
}

// rollback restores component values and the running hash to the given undo
// position.
func (j *Journal) rollback(mark int, hash uint64) {
	for len(j.undo) > mark {
		n := len(j.undo) - 1
		c := j.undo[n]
		j.undo = j.undo[:n]
		j.parts[c.index].restore(c.old)
		j.ids[c.index] = c.old
	}
	j.hash = hash
}

// audit recomputes component IDs and the hash without trusting the declared
// write set.
func (j *Journal) audit() error {
	var sum uint64
	for i, p := range j.parts {
		id := p.intern()
		if id != j.ids[i] {
			if p.touch != nil {
				return fmt.Errorf("write to array part %d without Access or without Touch for each index", i)
			}
			return fmt.Errorf("undeclared write to part %d", i)
		}
		salt := uint64(i) << 32
		sum ^= maphash.Comparable(Seed, salt) ^ maphash.Comparable(Seed, salt|uint64(id))
	}
	if sum != j.hash {
		return fmt.Errorf("incremental hash disagrees with full hash")
	}
	return nil
}

// canonicalKey checks the permuted state against the visited table, then
// restores the original actor IDs for replay.
func (x *traversal[S]) canonicalKey(s *S, j *Journal) bool {
	mark, hash := len(j.undo), j.hash
	*s = x.machine.Canonical(*s)
	for i := range j.parts {
		j.update(i)
	}
	known := j.seen.Known(j.hash, j.ids)
	j.rollback(mark, hash)
	return known
}

// compact binds the initial state to a fresh journal and explores it in place.
func (x *traversal[S]) compact() (err error) {
	var j Journal
	// Only a panic that also occurs without the journal has a
	// replayable path. Trace panics belong to the caller.
	defer func() {
		if j.comparing {
			err = x.planBug("reference panicked after compact operation succeeded: %v", err)
			return
		}
		p, ok := err.(*PanicFailure) //nolint:errorlint // Only a panic caught here can be a journal bug.
		if !ok || x.callback == TraceCallback {
			return
		}
		r := NewReplay(x.machine, x.opts)
		failure := r.Run(x.path)
		q, ok := Find[*PanicFailure](failure)
		if !ok || !slices.Equal(x.path, r.Path) {
			err = x.planBug("%v", err)
			return
		}
		match, issue := ComparePanics(p.Raw, q.Raw)
		switch {
		case issue != nil:
			err = fmt.Errorf("%w of type %T after steps %s", issue, p.Raw, Schedule(x.path))
		case match:
			err, x.path = failure, r.Path
		default:
			err = x.planBug("%v", err)
		}
	}()
	defer CatchPanic(&err)
	views := x.machine.observers()
	state := x.machine.Initial
	x.machine.Mutation.Bind(&j, &state)
	if x.opts.Rescan {
		// An array without touched indices scans its full contents.
		// Keep the change local to this search, even for shared plans.
		for i := range j.parts {
			j.parts[i].touch = nil
		}
	}
	if len(j.ids) < x.machine.Actors {
		return x.planBug("Bind registered %d parts for %d actor frames", len(j.ids), x.machine.Actors)
	}
	scratch := x.machine.bind.Execution.Scratch()
	if scratch != nil {
		j.seen = scratch.TakeCompact()
	}
	if err := j.seen.Reserve(x.opts.ExpectedStates, len(j.ids)); err != nil {
		return err
	}
	defer func() {
		x.stats.States = j.seen.Count()
		if scratch != nil {
			scratch.PutCompact(j.seen)
			j.seen = visited.Rows{}
		}
	}()
	x.stats.Complete, err = x.mutate(&state, &j, &views)
	return err
}

// mutate applies each variant, visits new states and undoes the writes before
// trying the next variant.
func (x *traversal[S]) mutate(s *S, j *Journal, views *Observers[S]) (bool, error) {
	m := &x.machine
	ops := m.Mutation
	fields := len(j.ids) - m.Actors
	leaf := true
	for id := 0; id <= m.Actors; id++ {
		if id == m.Actors && views.Delay == nil {
			break
		}
		if x.outOfRuns() {
			return false, nil
		}
		var c Choice
		var n int
		if id == m.Actors {
			c.Actor = -1
			c.Delay = views.Delay(s)
			if x.opts.Audit {
				j.comparing = true
				want := m.Delay(*s)
				j.comparing = false
				if !sameClockStep(want, c.Delay) {
					return false, x.planBug("clock offer is %s, expected %s", c.Delay, want)
				}
			}
			if c.Delay <= 0 {
				break
			}
			n = 1
		} else {
			c.Actor = id
			c.Label, n = ops.Offer(s, id)
			// A negative count is the caller's mistake only if the machine
			// returns it too.
			if x.opts.Audit || n < 0 {
				j.comparing = true
				name, count := m.Offer(*s, id)
				j.comparing = false
				if name != c.Label || count != n {
					return false, x.planBug("offer for actor %d is %q/%d, expected %q/%d", id, c.Label, n, name, count)
				}
			}
		}
		if n < 0 {
			negativeCount(id)
		}
		// An enabled actor skipped by symmetry still makes s an inner node.
		if n > 0 && c.Actor >= 0 && x.opts.Symmetry && views.Representative != nil && !views.Representative(s, id) {
			leaf = false
			continue
		}
		for v := range n {
			leaf = false
			c.Variant = v
			if ok, err := x.beginStep(c); !ok {
				return false, err
			}
			mark, hash := len(j.undo), j.hash
			a := Access{Unknown: true}
			if c.Actor >= 0 {
				a = ops.Access(s, id)
				if !a.Unknown && !a.Probe && a.Write>>fields != 0 {
					return false, x.planBug("write mask %#x exceeds %d world parts", a.Write, fields)
				}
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
			if before != nil {
				j.comparing = true
				same := m.Resume(*before, c) == *s
				j.comparing = false
				if !same {
					return false, x.planBug("mutation differs from Resume")
				}
			}
			if views.Check != nil {
				if err := views.Check(s); err != nil {
					return false, err
				}
			}
			j.updateStep(a, c, fields, ops.SharedFrames)
			if before != nil {
				if err := j.audit(); err != nil {
					return false, x.planBug("%v", err)
				}
			}
			var known bool
			if x.opts.Symmetry {
				known = x.canonicalKey(s, j)
			} else {
				known = j.seen.Known(j.hash, j.ids)
			}
			if known {
				x.finish()
			} else if ok, err := x.mutate(s, j, views); !ok || err != nil {
				return false, err
			}
			j.rollback(mark, hash)
			if before != nil {
				if *s != *before {
					return false, x.planBug("rollback did not restore the state")
				}
				if err := j.audit(); err != nil {
					return false, x.planBug("%v", err)
				}
			}
			x.path = x.path[:len(x.path)-1]
		}
	}
	if leaf {
		if views.Terminal != nil {
			if err := views.Terminal(s); err != nil {
				return false, err
			}
		}
		x.finish()
	}
	return true, nil
}

package schedtest

import "math/bits"

// footprint summarizes each actor's reads and writes across possible
// continuations.
type footprint []Access

// include merges another suffix into the summary, treating speculative
// accesses as unknown.
func (a footprint) include(b footprint) {
	for i, v := range b {
		a[i].Read |= v.Read
		a[i].Write |= v.Write
		a[i].Unknown = a[i].Unknown || v.Unknown || v.Probe
	}
}

// conflicts reports whether another actor might affect the first operation or
// its readiness.
func (a footprint) conflicts(actor int, first Access) bool {
	if first.Unknown || first.Probe {
		return true
	}
	for id, b := range a {
		if id != actor && (b.Unknown || b.Probe || first.Write&(b.Read|b.Write) != 0 || first.Read&b.Write != 0) {
			return true
		}
	}
	return false
}

// dpor explores a serial safety search with dynamic backtracking and caches
// suffixes by state.
func (x *traversal[S]) dpor() (err error) {
	memo := make(map[S]footprint, x.opts.ExpectedStates)
	defer func() { x.stats.States = max(len(memo)-1, 0) }()
	defer catchPanic(&err)
	width := x.machine.Actors
	if x.machine.Delay != nil {
		width++
	}
	unknown := make(footprint, width)
	for i := range unknown {
		unknown[i].Unknown = true
	}
	_, x.stats.Complete, err = x.backtrack(x.machine.Initial, memo, unknown)
	return err
}

// backtrack explores one enabled actor first. If any continuation can conflict
// with that step, it also explores the other enabled actors.
func (x *traversal[S]) backtrack(s S, memo map[S]footprint, unknown footprint) (footprint, bool, error) {
	m := &x.machine
	key := s
	if x.opts.Symmetry {
		x.callback = reductionCallback
		key = m.Canonical(s)
		x.callback = noCallback
	}
	if prior, ok := memo[key]; ok {
		x.finish()
		// A summary in progress says nothing about the rest of the cycle.
		// Symmetric visits can rename actors and addresses. A summary
		// indexed by the earlier actor numbers cannot justify pruning.
		if prior == nil || x.opts.Symmetry {
			prior = unknown
		}
		return prior, true, nil
	}
	memo[key] = nil
	effects := make(footprint, len(unknown))
	var enabled uint64
	start := len(x.offers)
	var err error
	if x.offers, err = m.expand(x.offers, &s); err != nil {
		return nil, false, err
	}
	for _, a := range x.offers[start:] {
		if a.choice.Actor < 0 {
			enabled |= 1 << m.Actors
		} else {
			enabled |= 1 << a.choice.Actor
		}
	}
	x.callback = reductionCallback
	for i := range m.Actors {
		effects[i] = m.Access(s, i)
	}
	if m.Delay != nil {
		effects[m.Actors] = m.ClockAccess(s)
	}
	x.callback = noCallback
	if enabled == 0 {
		x.finish()
	}
	first := bits.TrailingZeros64(enabled)
	pending := enabled & -enabled
	for pending != 0 {
		id := bits.TrailingZeros64(pending)
		pending &^= 1 << id
		a := x.offers[start+bits.OnesCount64(enabled&(1<<id-1))]
		c := a.choice
		op := effects[id]
		for v := range a.count {
			c.Variant = v
			if ok, err := x.beginStep(c); !ok {
				return nil, false, err
			}
			next := m.Resume(s, c)
			if m.Check != nil {
				if err := m.Check(next); err != nil {
					return nil, false, err
				}
			}
			child, complete, err := x.backtrack(next, memo, unknown)
			if !complete || err != nil {
				return nil, false, err
			}
			x.path = x.path[:len(x.path)-1]
			effects.include(child)
		}
		if id == first && effects.conflicts(id, op) {
			pending = enabled &^ (1 << id)
		}
	}
	x.offers = x.offers[:start]
	memo[key] = effects
	return effects, true, nil
}

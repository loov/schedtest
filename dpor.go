package schedtest

import (
	"fmt"
	"math/bits"
)

// DPOR explores a serial safety machine using dynamic backtracking.
// Access must cover guard reads even for disabled actors, every variant,
// and reads by safety checks. A disjoint step must leave that footprint
// unchanged. Use VerifyReductions on small instances first.
func DPOR(o *Options) { o.DPOR = true }

type footprint []Access

func (a footprint) include(b footprint) {
	for i, v := range b {
		a[i].Read |= v.Read
		a[i].Write |= v.Write
		a[i].Unknown = a[i].Unknown || v.Unknown || v.Probe
	}
}

// Can the first operation of actor move in front of every sequence
// of other actors? Include readiness tests, since a write can prevent
// a later step from ever becoming enabled.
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

func (x *traversal[S]) dpor() (err error) {
	defer catchPanic(&err)
	memo := make(map[S]footprint, x.opts.ExpectedStates)
	_, x.stats.Complete, err = x.backtrack(x.machine.Initial, memo)
	x.stats.States = len(memo) - 1
	return err
}

// Start with one actor. Summarize the reads and writes of every suffix
// below it, including branches reached through a previous visit. If a
// dependent operation can race with the first step, put every alternative
// back in the set. Otherwise the first step can move to the front without
// changing a guard, a check or the terminal state.
func (x *traversal[S]) backtrack(s S, memo map[S]footprint) (footprint, bool, error) {
	m := &x.machine
	width := m.Actors
	if m.Delay != nil {
		width++
	}
	key := s
	if x.opts.Symmetry {
		key = m.Canonical(s)
	}
	if prior, ok := memo[key]; ok {
		x.finish()
		// A summary in progress says nothing about the rest of the cycle.
		// Symmetric visits can rename actors and addresses. A summary
		// indexed by the earlier actor numbers cannot justify pruning.
		if prior == nil || x.opts.Symmetry {
			prior = make(footprint, width)
			for i := range prior {
				prior[i].Unknown = true
			}
		}
		return prior, true, nil
	}
	memo[key] = nil
	effects := make(footprint, width)
	var enabled uint64
	for i := range m.Actors {
		_, n := m.Offer(s, i)
		if n < 0 {
			return nil, false, fmt.Errorf("negative variant count for actor %d", i)
		}
		if n > 0 {
			enabled |= 1 << i
		}
		effects[i] = m.Access(s, i)
	}
	if m.Delay != nil {
		effects[m.Actors] = m.ClockAccess(s)
		if m.Delay(s) > 0 {
			enabled |= 1 << m.Actors
		}
	}
	if enabled == 0 {
		if m.Terminal != nil {
			if err := m.Terminal(s); err != nil {
				return nil, false, err
			}
		}
		x.finish()
	}
	first := bits.TrailingZeros64(enabled)
	pending := enabled & -enabled
	for pending != 0 {
		id := bits.TrailingZeros64(pending)
		pending &^= 1 << id
		c := Choice{Actor: id}
		n := 1
		if id == m.Actors {
			c.Actor = -1
			c.Delay = m.Delay(s)
		} else {
			c.Label, n = m.Offer(s, id)
		}
		op := effects[id]
		for v := range n {
			if x.expired() || x.opts.MaxRuns > 0 && x.stats.Runs >= x.opts.MaxRuns {
				return nil, false, nil
			}
			if len(x.path) >= x.opts.MaxSteps {
				return nil, false, fmt.Errorf("path longer than %d steps", x.opts.MaxSteps)
			}
			c.Variant = v
			x.path = append(x.path, c)
			x.stats.Steps++
			next := m.Resume(s, c)
			if m.Check != nil {
				if err := m.Check(next); err != nil {
					return nil, false, err
				}
			}
			child, complete, err := x.backtrack(next, memo)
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
	memo[key] = effects
	return effects, true, nil
}

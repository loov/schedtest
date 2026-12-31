package search

import (
	"math/bits"
)

// Speculative steps charge no path or step counts. The snapshots they
// retain and the time they spend still count toward the search limits.
func (x *traversal[S]) probeStopped() bool {
	return x.storage.check() != nil || Past(x.deadline)
}

// commutes checks that both orders stay enabled and reach the same state for
// every variant. A panic during the probe leaves the choice for ordinary
// traversal.
func (x *traversal[S]) commutes(s, next S, c Choice, actor int) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	m := &x.machine
	label, n := m.Offer(s, actor)
	after, count := m.Offer(next, actor)
	if n <= 0 || after != label || count != n {
		return false
	}
	for v := range n {
		if x.probeStopped() {
			return false
		}
		other := Choice{Actor: actor, Variant: v, Label: label}
		first := m.Resume(s, other)
		if name, variants := m.Offer(first, c.Actor); name != c.Label || variants <= c.Variant {
			return false
		}
		if x.probeStopped() {
			return false
		}
		second := m.Resume(first, c)
		if x.probeStopped() || second != m.Resume(next, other) {
			return false
		}
	}
	return true
}

// dynamicSleep keeps only sleeping actors whose variants still commute with c.
// A clock advance wakes every sleeper, since Offer has no clock actor to probe.
func (x *traversal[S]) dynamicSleep(s, next S, c Choice, sleep uint64) (uint64, bool) {
	if c.Actor < 0 {
		return 0, true
	}
	var kept uint64
	for sleep != 0 {
		id := bits.TrailingZeros64(sleep)
		if x.commutes(s, next, c, id) {
			kept |= 1 << id
		}
		if x.probeStopped() {
			return 0, false
		}
		sleep &= sleep - 1
	}
	return kept, true
}

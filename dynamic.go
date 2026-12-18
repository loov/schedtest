package schedtest

import "math/bits"

// commutes checks that both orders stay enabled and reach the same state for
// every variant. A panic during the probe leaves the choice for ordinary
// traversal.
func (m Machine[Snapshot]) commutes(s, next Snapshot, c Choice, actor int) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	label, n := m.Offer(s, actor)
	after, count := m.Offer(next, actor)
	if n <= 0 || after != label || count != n {
		return false
	}
	for v := range n {
		other := Choice{Actor: actor, Variant: v, Label: label}
		first := m.Resume(s, other)
		if name, variants := m.Offer(first, c.Actor); name != c.Label || variants <= c.Variant {
			return false
		}
		if m.Resume(first, c) != m.Resume(next, other) {
			return false
		}
	}
	return true
}

// dynamicSleep keeps only sleeping actors whose variants still commute with c.
// A clock advance wakes every sleeper, since Offer has no clock actor to probe.
func (m Machine[Snapshot]) dynamicSleep(s, next Snapshot, c Choice, sleep uint64) uint64 {
	if c.Actor < 0 {
		return 0
	}
	var kept uint64
	for sleep != 0 {
		id := bits.TrailingZeros64(sleep)
		if m.commutes(s, next, c, id) {
			kept |= 1 << id
		}
		sleep &= sleep - 1
	}
	return kept
}

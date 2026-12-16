package schedtest

import "math/bits"

// DynamicOrder tries pairs of steps in both orders to find independent
// choices without access metadata. Resume must have no side effects outside
// its return value.
func DynamicOrder(o *Options) { o.DynamicOrder = true }

// A sleeping actor can stay asleep across a step only if every one of
// its variants is still available and both orders have the same result.
// A failed speculative step is a dependency. Let ordinary traversal
// execute it so a panic has a real, reproducible path.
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

func (m Machine[Snapshot]) dynamicSleep(s, next Snapshot, c Choice, sleep uint64) uint64 {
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

package schedtest

import "math/bits"

// Access uses one bit per resource to track reads and writes through
// the next scheduling point. Include every variant and any effects on
// other actors' readiness. Set Unknown if the list may be incomplete.
// Set Probe to check both orders with Resume instead. This requires
// side-effect-free transitions, as for ReductionDynamicOrder. DPOR does
// not probe and treats Probe as Unknown.
type Access struct {
	Read, Write uint64
	Unknown     bool
	Probe       bool // Compare both orders when addresses can move.
	// exact, when set, lists the memory words the step read and wrote.
	// Read and Write then hold only the other resources.
	exact *wordSet
}

// wordSet holds sorted, distinct word addresses.
type wordSet struct{ reads, writes []int64 }

// stepRecord holds the accesses of a search's last step and whether its
// collection moved objects. The word sets are reused by the next step.
type stepRecord struct {
	access Access
	moved  bool
	words  wordSet
}

// independent reports whether two known access sets can run in either order
// without touching a common write.
func (a Access) independent(b Access) bool {
	if a.Write&(b.Read|b.Write) != 0 || b.Write&a.Read != 0 {
		return false
	}
	if a.exact == nil || b.exact == nil {
		return a.exact == nil && b.exact == nil
	}
	return !overlap(a.exact.writes, b.exact.reads) && !overlap(a.exact.writes, b.exact.writes) && !overlap(b.exact.writes, a.exact.reads)
}

// overlap reports whether two sorted lists share an element.
func overlap(x, y []int64) bool {
	for len(x) > 0 && len(y) > 0 {
		switch {
		case x[0] == y[0]:
			return true
		case x[0] < y[0]:
			x = x[1:]
		default:
			y = y[1:]
		}
	}
	return false
}

// mergeSorted merges two sorted lists without duplicates.
func mergeSorted(x, y []int64) []int64 {
	out := make([]int64, 0, len(x)+len(y))
	for len(x) > 0 || len(y) > 0 {
		switch {
		case len(y) == 0 || len(x) > 0 && x[0] < y[0]:
			out = append(out, x[0])
			x = x[1:]
		case len(x) == 0 || y[0] < x[0]:
			out = append(out, y[0])
			y = y[1:]
		default:
			out = append(out, x[0])
			x, y = x[1:], y[1:]
		}
	}
	return out
}

// sleepSet carries previously explored siblings across independent steps.
// A conflict wakes the actor, so both relative orders will be tried.
// All variants of a sibling must have been explored before adding it.
func sleepSet[S any](s S, actor int, earlier uint64, access func(S, int) Access) (child, probe uint64) {
	if earlier == 0 || actor < 0 {
		return 0, 0
	}
	a := access(s, actor)
	if a.Unknown {
		return 0, 0
	}
	for earlier != 0 {
		i := bits.TrailingZeros64(earlier)
		b := access(s, i)
		switch {
		case b.Unknown:
		case a.Probe || b.Probe:
			probe |= 1 << i
		case a.independent(b):
			child |= 1 << i
		}
		earlier &= earlier - 1
	}
	return child, probe
}

// merge combines the accesses of two variants of one actor.
func (a Access) merge(b Access) Access {
	m := Access{Read: a.Read | b.Read, Write: a.Write | b.Write, Unknown: a.Unknown || b.Unknown, Probe: a.Probe || b.Probe}
	switch {
	case a.exact == nil:
		m.exact = b.exact
	case b.exact == nil:
		m.exact = a.exact
	default:
		m.exact = &wordSet{mergeSorted(a.exact.reads, b.exact.reads), mergeSorted(a.exact.writes, b.exact.writes)}
	}
	return m
}

// stepSleep chooses the sleepers that stay asleep after a step with
// accesses a. Sleepers' accesses come from their own steps at this depth
// or an ancestor. A step whose collection moved objects changes their
// addresses, so its child starts without sleepers.
func (x *traversal[S]) stepSleep(depth, actor int, earlier uint64, a Access, moved bool) (child, probe uint64) {
	if actor < 0 || a.Unknown || moved {
		return 0, 0
	}
	for ; earlier != 0; earlier &= earlier - 1 {
		i := bits.TrailingZeros64(earlier)
		b := x.sleepAccess[depth][i]
		switch {
		case b.Unknown:
		case a.Probe || b.Probe:
			probe |= 1 << i
		case a.independent(b):
			child |= 1 << i
		}
	}
	return child, probe
}

// keep copies a's word sets out of the machine's buffer into the
// traversal's arena, which visit releases on return.
func (x *traversal[S]) keep(a Access) Access {
	if a.exact == nil {
		return a
	}
	start, n := len(x.words), len(a.exact.reads)
	x.words = append(x.words, a.exact.reads...)
	x.words = append(x.words, a.exact.writes...)
	x.sets = append(x.sets, wordSet{x.words[start : start+n : start+n], x.words[start+n : len(x.words) : len(x.words)]})
	a.exact = &x.sets[len(x.sets)-1]
	return a
}

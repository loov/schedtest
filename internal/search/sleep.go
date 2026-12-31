package search

import (
	"math/bits"
	"slices"
)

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
	exact *WordSet
}

// wordSet holds sorted, distinct word addresses.
type WordSet struct{ Reads, Writes []int64 }

// stepRecord holds the accesses of a search's last step and whether its
// collection moved objects. The word sets are reused by the next step.
type StepRecord struct {
	Access Access
	Moved  bool
	Words  WordSet
}

// independent reports whether two known access sets can run in either order
// without touching a common write.
func Independent(a, b Access) bool {
	if a.Write&(b.Read|b.Write) != 0 || b.Write&a.Read != 0 {
		return false
	}
	if a.exact == nil || b.exact == nil {
		return a.exact == nil && b.exact == nil
	}
	return !overlap(a.exact.Writes, b.exact.Reads) && !overlap(a.exact.Writes, b.exact.Writes) && !overlap(b.exact.Writes, a.exact.Reads)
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
		case Independent(a, b):
			child |= 1 << i
		}
		earlier &= earlier - 1
	}
	return child, probe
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
		case Independent(a, b):
			child |= 1 << i
		}
	}
	return child, probe
}

// keepWords forms the union once after all variants of an actor.
// The machine already sorted and compacted each individual step.
func (x *traversal[S]) keepWords(r, w, count int) *WordSet {
	reads, writes := x.reads[r:], x.writes[w:]
	if count > 1 {
		slices.Sort(reads)
		slices.Sort(writes)
		reads = slices.Compact(reads)
		writes = slices.Compact(writes)
		x.reads = x.reads[:r+len(reads)]
		x.writes = x.writes[:w+len(writes)]
	}
	x.sets = append(x.sets, WordSet{slices.Clip(reads), slices.Clip(writes)})
	return &x.sets[len(x.sets)-1]
}

// FinishWords records the exact access sets until the next step.
func (r *StepRecord) FinishWords() {
	w := &r.Words
	slices.Sort(w.Reads)
	slices.Sort(w.Writes)
	w.Reads, w.Writes = slices.Compact(w.Reads), slices.Compact(w.Writes)
	r.Access.exact = w
}

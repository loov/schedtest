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
}

// independent reports whether two known access sets can run in either order
// without touching a common write.
func (a Access) independent(b Access) bool {
	return a.Write&(b.Read|b.Write) == 0 && b.Write&a.Read == 0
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

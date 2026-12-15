// Package scheduler contains the search policies for value machines.
package scheduler

import "math/bits"

// Access is the union of an actor's possible accesses until its next
// gate. Unknown operations conflict with everything.
type Access struct {
	Read, Write uint64
	Unknown     bool
}

func (a Access) independent(b Access) bool {
	return !a.Unknown && !b.Unknown && a.Write&(b.Read|b.Write) == 0 && b.Write&a.Read == 0
}

// Sleep carries previously explored siblings across independent steps.
// A conflict wakes the actor, so both relative orders will be tried.
// All variants of a sibling must have been explored before adding it.
func Sleep[S any](s S, actor int, earlier uint64, access func(S, int) Access) uint64 {
	if earlier == 0 || actor < 0 {
		return 0
	}
	a := access(s, actor)
	var child uint64
	for earlier != 0 {
		i := bits.TrailingZeros64(earlier)
		if a.independent(access(s, i)) {
			child |= 1 << i
		}
		earlier &= earlier - 1
	}
	return child
}

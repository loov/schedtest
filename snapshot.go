package schedtest

import "math/bits"

// LockState records whether a controlled mutex is locked.
type LockState bool

// Ready returns one for an unlocked mutex and zero for a held mutex.
func (m LockState) Ready() int {
	if m {
		return 0
	}
	return 1
}

// Lock takes the modeled mutex and panics if the operation would block.
func (m *LockState) Lock() {
	if *m {
		panic("schedtest: blocked lock")
	}
	*m = true
}

// Unlock releases the modeled mutex and panics if it was already free.
func (m *LockState) Unlock() {
	if !*m {
		panic("schedtest: unlock of unlocked mutex")
	}
	*m = false
}

// Waiters records which actors are waiting for notification.
type Waiters uint64

// Wait releases m and registers actor id for notification in one step.
func (w *Waiters) Wait(m *LockState, id int) { m.Unlock(); *w |= 1 << id }

// Ready returns one when actor id has been notified and can reacquire m, or
// zero otherwise.
func (w Waiters) Ready(m LockState, id int) int {
	if w&(1<<id) != 0 {
		return 0
	}
	return m.Ready()
}

// Count returns the number of possible recipients of a signal. The caller must
// hold m.
func (w Waiters) Count(m LockState) int {
	if !m {
		panic("schedtest: Signal requires its mutex")
	}
	return bits.OnesCount64(uint64(w))
}

// Signal notifies the waiter at zero-based position pick in actor order. The
// caller must hold m.
func (w *Waiters) Signal(m LockState, pick int) {
	w.Count(m)
	mask := *w
	for range pick {
		mask &= mask - 1
	}
	*w &^= mask & -mask
}

// Broadcast notifies every waiter. Each must still reacquire m before
// proceeding.
func (w *Waiters) Broadcast(m LockState) {
	if !m {
		panic("schedtest: Broadcast requires its mutex")
	}
	*w = 0
}

// Contains reports whether the actor is still waiting for notification.
func (w Waiters) Contains(id int) bool { return w&(1<<id) != 0 }

// Swap permutes waiter identities together with the corresponding frames.
func (w *Waiters) Swap(i, j int) {
	if w.Contains(i) != w.Contains(j) {
		*w ^= 1<<i | 1<<j
	}
}

// Snapshot returns the current lock state from a scheduler callback.
func (m *Mutex) Snapshot() LockState { return LockState(m.locked) }

// Snapshot returns the current waiters in a run of at most 64 actors.
func (c *Cond) Snapshot() Waiters {
	if len(c.waiting) > 64 {
		panic("schedtest: too many waiters for snapshot")
	}
	var w Waiters
	for i, waiting := range c.waiting {
		if waiting {
			w |= 1 << i
		}
	}
	return w
}

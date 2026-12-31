package schedtest

import (
	"fmt"
	"math/bits"
)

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
		panic("sync: unlock of unlocked mutex")
	}
	*m = false
}

// Waiters records which actors are waiting for notification. It holds actor
// ids 0 to 63 and panics for any other id.
//
// Count, Signal and Broadcast require the caller to hold the mutex, although
// Go's sync.Cond does not. Waiters mirrors the native Cond, which needs the
// lock to keep the set of candidates fixed while the scheduler picks one.
type Waiters uint64

// waiter returns the bit for actor id.
func waiter(id int) Waiters {
	if id < 0 || id >= 64 {
		panic(fmt.Sprintf("schedtest: Waiters cannot hold actor %d", id))
	}
	return 1 << id
}

// held panics unless m is locked for the named operation.
func held(m LockState, op string) {
	if !m {
		panic("schedtest: " + op + " requires its mutex")
	}
}

// Wait releases m and registers actor id for notification in one step.
func (w *Waiters) Wait(m *LockState, id int) {
	bit := waiter(id)
	m.Unlock()
	*w |= bit
}

// Add registers actor id for notification. A condition over an RWMutex
// calls it after releasing the lock in the same step.
func (w *Waiters) Add(id int) { *w |= waiter(id) }

// Ready returns one when actor id has been notified and can reacquire m, or
// zero otherwise.
func (w Waiters) Ready(m LockState, id int) int {
	if w.Contains(id) {
		return 0
	}
	return m.Ready()
}

// Count returns the number of possible recipients of a signal. The caller must
// hold m.
func (w Waiters) Count(m LockState) int {
	held(m, "Count")
	return bits.OnesCount64(uint64(w))
}

// Signal notifies the waiter at zero-based position pick in actor order. Like
// sync.Cond.Signal it does nothing when no actor waits. The caller must hold m.
func (w *Waiters) Signal(m LockState, pick int) {
	held(m, "Signal")
	if *w == 0 {
		return
	}
	if pick < 0 || pick >= w.Count(m) {
		panic(fmt.Sprintf("schedtest: Signal pick %d has no waiter", pick))
	}
	mask := *w
	for range pick {
		mask &= mask - 1
	}
	*w &^= mask & -mask
}

// Broadcast notifies every waiter. Each must still reacquire m before
// proceeding.
func (w *Waiters) Broadcast(m LockState) {
	held(m, "Broadcast")
	*w = 0
}

// Contains reports whether the actor is still waiting for notification.
func (w Waiters) Contains(id int) bool { return w&waiter(id) != 0 }

// Swap permutes waiter identities together with the corresponding frames.
func (w *Waiters) Swap(i, j int) {
	if w.Contains(i) != w.Contains(j) {
		*w ^= waiter(i) | waiter(j)
	}
}

// Snapshot returns the current lock state from a scheduler callback.
func (m *Mutex) Snapshot() LockState { return LockState(m.owner != nil) }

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

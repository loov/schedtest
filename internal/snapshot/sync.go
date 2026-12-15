// Package snapshot holds copyable synchronization state for generated plans.
package snapshot

import "math/bits"

type Mutex bool

func (m Mutex) Ready() int {
	if m {
		return 0
	}
	return 1
}

func (m *Mutex) Lock() {
	if *m {
		panic("schedtest: blocked lock")
	}
	*m = true
}

func (m *Mutex) Unlock() {
	if !*m {
		panic("schedtest: unlock of unlocked mutex")
	}
	*m = false
}

// Waiters uses the actor registration index as the bit position.
type Waiters uint64

func (w *Waiters) Wait(m *Mutex, id int) { m.Unlock(); *w |= 1 << id }

func (w Waiters) Ready(m Mutex, id int) int {
	if w&(1<<id) != 0 {
		return 0
	}
	return m.Ready()
}

func (w Waiters) Count(m Mutex) int {
	if !m {
		panic("schedtest: Signal requires its mutex")
	}
	return bits.OnesCount64(uint64(w))
}

func (w *Waiters) Signal(m Mutex, pick int) {
	w.Count(m)
	mask := *w
	for range pick {
		mask &= mask - 1
	}
	*w &^= mask & -mask
}

func (w *Waiters) Broadcast(m Mutex) {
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

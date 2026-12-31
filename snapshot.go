package schedtest

import (
	"github.com/loov/schedtest/machine"
)

// Snapshot returns the current lock state from a scheduler callback.
func (m *Mutex) Snapshot() machine.LockState { return machine.LockState(m.owner != nil) }

// Snapshot returns the current waiters in a run of at most 64 actors.
func (c *Cond) Snapshot() machine.Waiters {
	if len(c.waiting) > 64 {
		panic("schedtest: too many waiters for snapshot")
	}
	var w machine.Waiters
	for i, waiting := range c.waiting {
		if waiting {
			w |= 1 << i
		}
	}
	return w
}

package schedtest

import (
	"fmt"

	"github.com/loov/schedtest/internal/snapshot"
)

// LockState records whether a controlled mutex is locked.
type LockState = snapshot.Mutex

// Waiters records which actors are waiting for notification.
type Waiters = snapshot.Waiters

// Deadlock identifies an unfinished actor with no possible next step.
type Deadlock int

func (d Deadlock) Error() string { return fmt.Sprintf("deadlock: actor %d is blocked", int(d)) }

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

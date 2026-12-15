package schedtest

import (
	"fmt"
	"github.com/loov/schedtest/internal/snapshot"
)

// LockState and Waiters are value types used by generated machines.
type LockState = snapshot.Mutex

type Waiters = snapshot.Waiters

// Deadlock identifies an unfinished actor with no possible next step.
type Deadlock int

func (d Deadlock) Error() string { return fmt.Sprintf("deadlock: actor %d is blocked", int(d)) }

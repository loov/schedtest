package schedtest

import "runtime"

// Mutex models a mutex whose acquisitions are scheduler choices. Use
// only in registered actors, one operation at a time. Do not copy it.
// A blocked acquisition uses the actor's gate, so synctest can settle
// even when another actor parks while holding this lock.
type Mutex struct {
	run    *Run
	id     int
	label  string
	locked bool
}

// NewMutex registers an unlocked mutex during setup. The name is for traces.
func (r *Run) NewMutex(name string) *Mutex {
	m := &Mutex{run: r, id: len(r.locks), label: "lock " + name}
	r.locks = append(r.locks, m)
	return m
}

// Lock blocks until the scheduler lets the actor acquire the mutex.
// If the path ends first, the actor exits and runs its defers.
func (m *Mutex) Lock(a *Actor) {
	m.acquire(a, nil, m.label, callerSite(1))
}

// acquire parks the actor until the scheduler lets it take the mutex,
// including after a condition wait.
func (m *Mutex) acquire(a *Actor, c *Cond, label string, site uintptr) {
	if a.runOwner != m.run {
		panic("schedtest: lock belongs to another run")
	}
	if a.park(offer{label: label, variants: 1, lock: m, cond: c, site: site}) < 0 {
		runtime.Goexit()
	}
	m.locked = true
}

// Unlock releases m. All eligible contenders compete at the next decision.
func (m *Mutex) Unlock() {
	if m.run.stopping { // a deferred unlock after a cancelled Wait
		return
	}
	if !m.locked {
		panic("schedtest: unlock of unlocked mutex")
	}
	m.locked = false
}

// Cond models a condition variable associated with a controlled mutex.
// Wait, Signal and Broadcast must run with the mutex held. In particular,
// a Signal choosing among several waiters needs a stable set of candidates.
type Cond struct {
	mu      *Mutex
	id      int
	label   string
	waiting []bool // indexed by registration order
}

// NewCond registers a condition during setup.
func (m *Mutex) NewCond(name string) *Cond {
	r := m.run
	c := &Cond{mu: m, id: len(r.conds), label: name}
	r.conds = append(r.conds, c)
	return c
}

// Wait registers the actor before releasing the lock. After notification,
// the actor competes with new callers to reacquire it. Wait returns with
// the lock held. If the path ends first, the actor exits and runs its defers.
func (c *Cond) Wait(a *Actor) {
	if a.runOwner != c.mu.run {
		panic("schedtest: condition belongs to another run")
	}
	if c.waiting == nil {
		c.waiting = make([]bool, len(c.mu.run.actors))
	}
	c.waiting[a.id] = true
	c.mu.Unlock()
	c.mu.acquire(a, c, "reacquire "+c.label, callerSite(1))
}

// Signal wakes one waiter. When several are waiting the scheduler
// explores each possible recipient in actor registration order.
func (c *Cond) Signal(a *Actor) {
	if !c.mu.locked || a.runOwner != c.mu.run {
		panic("schedtest: Signal requires its mutex")
	}
	n := 0
	for _, waiting := range c.waiting {
		if waiting {
			n++
		}
	}
	pick := 0
	if n > 1 {
		pick = a.choose("signal "+c.label, n, callerSite(1))
		if pick < 0 {
			runtime.Goexit()
		}
	}
	for i, waiting := range c.waiting {
		if waiting {
			if pick == 0 {
				c.waiting[i] = false
				return
			}
			pick--
		}
	}
}

// Broadcast notifies all current waiters. It does not release the lock.
func (c *Cond) Broadcast() {
	if !c.mu.locked {
		panic("schedtest: Broadcast requires its mutex")
	}
	clear(c.waiting)
}

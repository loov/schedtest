package native

import "github.com/loov/schedtest/internal/search"

// Mutex models a mutex whose acquisitions are scheduler choices. Use
// only in registered actors, one operation at a time. Do not copy it.
// A blocked acquisition uses the actor's gate, so synctest can settle
// even when another actor parks while holding this lock.
type Mutex struct {
	run   *Scheduler
	id    int
	label string
	owner *Actor
	// A deferred unlock can span Cond.Wait or an explicit Unlock and
	// Lock. Only an actor that has held this mutex can owe such a call.
	acquired []bool
}

// NewMutex registers an unlocked mutex during setup. The name is for traces.
func (r *Scheduler) NewMutex(name string) *Mutex {
	r.requireSetup("NewMutex")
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
	if a == nil || a.runOwner != m.run {
		panic(search.Misuse("schedtest: lock belongs to another run"))
	}
	if a.park(offer{label: label, variants: 1, lock: m, cond: c, site: site}) < 0 {
		a.exit()
	}
	if m.acquired == nil {
		m.acquired = make([]bool, len(m.run.actors))
	}
	m.acquired[a.id] = true
	m.owner = a
}

// Unlock releases m. All eligible contenders compete at the next decision.
func (m *Mutex) Unlock() {
	if m.run.stopping {
		// Released actors unwind concurrently.
		m.run.teardown.Lock()
		defer m.run.teardown.Unlock()
	}
	if m.owner == nil {
		panic("sync: unlock of unlocked mutex")
	}
	m.owner = nil
}

// Cond models a condition variable associated with a controlled mutex.
// Wait, Signal and Broadcast must run with the mutex held, although
// sync.Cond allows signalling without it. Actors woken natively in the
// same step can run at once, and the lock keeps the waiter set fixed
// while a Signal chooses among several candidates.
type Cond struct {
	mu      *Mutex
	id      int
	label   string
	waiting []bool // indexed by registration order
}

// NewCond registers a condition during setup.
func (m *Mutex) NewCond(name string) *Cond {
	r := m.run
	r.requireSetup("NewCond")
	c := &Cond{mu: m, id: r.nextCond, label: name}
	r.nextCond++
	return c
}

// Wait registers the actor before releasing the lock. After notification,
// the actor competes with new callers to reacquire it. Wait returns with
// the lock held. If the path ends first, the actor exits and runs its defers.
func (c *Cond) Wait(a *Actor) {
	if a == nil || a.runOwner != c.mu.run {
		panic(search.Misuse("schedtest: condition belongs to another run"))
	}
	if c.mu.owner != a {
		panic("schedtest: Wait requires its mutex")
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
	if c.mu.run.stopping {
		c.mu.run.teardown.Lock()
		defer c.mu.run.teardown.Unlock()
	}
	if a == nil || c.mu.owner != a {
		panic(search.Misuse("schedtest: Signal requires its mutex"))
	}
	if c.mu.run.stopping {
		return // no waiter can resume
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
			a.exit()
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
// Without an actor argument it can only check that the mutex is locked,
// not that the caller holds it as Signal does.
func (c *Cond) Broadcast() {
	if c.mu.run.stopping {
		c.mu.run.teardown.Lock()
		defer c.mu.run.teardown.Unlock()
	}
	if c.mu.owner == nil {
		panic(search.Misuse("schedtest: Broadcast requires its mutex"))
	}
	clear(c.waiting)
}

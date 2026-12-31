//lint:file-ignore U1000 The compiler looks up these lock operations by name.

package libmodel

import "sync"

// The model keeps a Locker that holds a *sync.Mutex as the mutex address
// and boxes every other Locker. These functions run when a Locker method
// is invoked through the interface. The direct calls to sync methods
// inside these helpers are intrinsics.

func mutexLock(m *sync.Mutex)        { m.Lock() }
func mutexUnlock(m *sync.Mutex)      { m.Unlock() }
func rwMutexLock(rw *sync.RWMutex)   { rw.Lock() }
func rwMutexUnlock(rw *sync.RWMutex) { rw.Unlock() }

// rlocker runs in place of the Locker that RWMutex.RLocker returns.
type rlocker sync.RWMutex

func (r *rlocker) Lock()   { (*sync.RWMutex)(r).RLock() }
func (r *rlocker) Unlock() { (*sync.RWMutex)(r).RUnlock() }

// RLocker runs in place of sync.RWMutex.RLocker.
func RLocker(rw *sync.RWMutex) sync.Locker { return (*rlocker)(rw) }

// condWait runs Cond.Wait for a Locker other than *sync.Mutex, in the
// order Go uses. Joining the wait list before Unlock means a notification
// between the two is not lost.
func condWait(c *sync.Cond) {
	condJoin(c)
	c.L.Unlock()
	condPark(c)
	condLock(c)
}

// condLock locks whatever c.L holds after the wakeup, as Go does. A Wait
// that began with a *sync.Mutex calls it when c.L has become another
// Locker since.
func condLock(c *sync.Cond) { c.L.Lock() }

// condJoin adds the actor to the wait list of c.
func condJoin(c *sync.Cond) {}

// condPark blocks until a notification removes the actor from the wait
// list of c.
func condPark(c *sync.Cond) {}

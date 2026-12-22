package schedtest

import "slices"

// Negative variant counts mark operations whose readiness depends on the
// current state. Guards keep the object's address in the mutex slot.
// Channel operations read their operands from the parked frame instead.
const (
	readLock = -1 - iota
	writeLock
	onceDo
	groupWait
	communication
	delivered
	writerArrived
)

// ready checks whether the actor's pending synchronization operation can
// proceed.
//
// A queued writer blocks every parked reader, even one that parked while
// an earlier writer held the lock. Go admits such readers before the next
// writer, but a parked reader has done nothing visible since it arrived, so
// the schedule that parks it after the next writer reaches the same
// outcomes. TestSemantics pins this.
func (s *image) ready(t *thread) bool {
	state := s.load(t.mutex)
	switch t.variants {
	case readLock:
		return state >= 0 && !s.writerParked(t.mutex)
	case onceDo:
		return state != 1
	case writerArrived:
		return true
	default:
		return state == 0
	}
}

// guard parks before a guarded operation and rejects attempts to block during
// setup. Taking a lock or passing a Once does not count as an act. Nobody
// else can take what the actor holds from then on, so the step could as
// well start later. WaitGroup.Wait holds nothing, and another actor can
// raise the counter again before the actor's next operation.
func (v *Executor) guard(addr int64, name string, guard int) bool {
	if addr == 0 {
		panic(nilDereference)
	}
	if addr < 0 || addr >= stackBase {
		panic(limitation("internal error: expected shared synchronization object"))
	}
	if v.setup {
		if !v.ready(&thread{mutex: addr, variants: guard}) {
			panic("blocked " + name + " during setup")
		}
		return false
	}
	// A writer queues in a step of its own. Go can preempt it between its
	// earlier writes and Lock, so readers that see those writes can still
	// take the lock first.
	if guard == writeLock && v.t.variants != writerArrived {
		if v.park(name, writerArrived) {
			v.t.mutex = addr
			return true
		}
		v.acted = false
		return false
	}
	// An arrived writer that finds the lock free takes it in the same step,
	// as Go's Lock does when no reader holds the lock. Only a held lock
	// leaves it queued. A reader that is parked at the free lock does not
	// matter. The step cannot depend on it, since parking records no write
	// that would keep partial order from swapping the two.
	if guard == writeLock && v.Load(addr) == 0 {
		v.t.variants = 0
		return false
	}
	if v.park(name, guard) {
		// Queuing a writer changes the readiness of every reader.
		if guard == writeLock && v.tracking != nil {
			v.tracking.Write |= resourceBit(addr)
		}
		v.t.mutex = addr
		return true
	}
	// The step could run because of what the object held. A Wait has no
	// other use for it, and partial order needs to know that an Add before
	// this step would have blocked it.
	v.Load(addr)
	v.acted = guard == groupWait
	return false
}

// writerParked reports whether a writer queues for the RWMutex at addr.
func (s *image) writerParked(addr int64) bool {
	for i := range s.actors {
		if t := &s.actors[i]; t.variants == writeLock && t.mutex == addr {
			return true
		}
	}
	return false
}

// tryRWMutex takes the RWMutex at addr if Lock or RLock would not block.
// A queued writer holds Go's writer mutex and has announced itself to
// readers, so it makes both attempts fail even while the lock is free.
func (v *Executor) tryRWMutex(addr int64, write bool) bool {
	if v.tracking != nil {
		// A queued writer changes the outcome.
		v.tracking.Read |= resourceBit(addr)
	}
	n := v.Load(addr)
	if n < 0 || write && n != 0 || v.writerParked(addr) {
		return false
	}
	if v.contract != 0 {
		return true
	}
	if write {
		v.Store(addr, -1)
		v.holdTried(addr)
	} else {
		v.Store(addr, n+1)
		v.holdTried(-addr)
	}
	return true
}

// release unlocks a reader or writer, or decrements a WaitGroup.
func (v *Executor) release(name string, addr int64) {
	notNil(addr)
	if v.contract != 0 && name != "sync.WaitGroup.Done" {
		return
	}
	n := v.Load(addr)
	switch name {
	case "sync.RWMutex.Unlock":
		if n != -1 {
			panic("sync: Unlock of unlocked RWMutex")
		}
		v.Store(addr, 0)
		v.drop(addr)
	case "sync.RWMutex.RUnlock":
		if n <= 0 {
			panic("sync: RUnlock of unlocked RWMutex")
		}
		v.Store(addr, n-1)
		v.drop(-addr)
	case "sync.WaitGroup.Done":
		v.add(addr, -1)
	default:
		panic(limitation("unsupported release " + name))
	}
}

// add applies a WaitGroup delta and rejects a negative counter. It does
// not detect Go's other WaitGroup misuse panics, such as Add racing with
// Wait or reuse before Wait returns.
func (v *Executor) add(addr, delta int64) {
	n := int64(int32(v.Load(addr) + delta))
	if n <= 0 || v.syncState {
		v.act()
	}
	v.Store(addr, n)
	if n < 0 {
		// Go panics after the change too, so a recovered counter stays
		// negative.
		panic(libraryPanic("sync: negative WaitGroup counter"))
	}
}

// heldBy returns the locks an actor holds, see thread.held.
func (s *image) heldBy(t *thread) []int64 {
	if t.held == 0 {
		return nil
	}
	held := s.values[t.held]
	if s.olds {
		held = held[:len(held)/2]
	}
	return held
}

// ownLocks returns the locks the current actor holds, for a check whose
// outcome depends on them. The check counts as a read of heldLocks, which
// only the release of another actor's lock writes.
func (v *Executor) ownLocks() []int64 {
	v.trackRead(heldLocks)
	return v.heldBy(v.t)
}

// hold records that the current actor took a lock. entry is the address
// of a mutex or write lock, or the negated address of a read lock.
func (v *Executor) hold(entry int64) {
	v.holdTried(entry)
	if v.holders {
		v.checkLockOrder(entry)
	}
}

// holdTried is hold for a lock taken by TryLock. It never blocks, so it
// cannot deadlock and may break the lock order.
func (v *Executor) holdTried(entry int64) {
	v.acted = v.acted || v.tryLocks
	if v.holders {
		// pack copies held, so it can use a stack buffer.
		var buf [16]int64
		held := append(append(buf[:0], v.heldBy(v.t)...), entry)
		if v.olds {
			v.taken = int64(len(v.t.frames))
			held = append(append(held, v.marksOf(v.t)...), v.pack(v.taken))
		}
		v.t.held = v.pack(held...)
	}
}

// drop records a release. Go lets another goroutine unlock a mutex, so a
// lock the current actor does not hold is taken from its holder.
func (v *Executor) drop(entry int64) {
	v.acted = true
	if !v.holders || v.release1(v.t, entry) {
		return
	}
	v.trackWrite(heldLocks)
	// The step depends on the locks other actors hold, and a cached step
	// restores only its own actor. Not finding a holder counts as well.
	if v.work != nil {
		v.work.record = nil
	}
	for i := range v.actors {
		if v.release1(&v.actors[i], entry) {
			return
		}
	}
}

// release1 removes one held entry from t and reports whether it found it.
func (v *Executor) release1(t *thread, entry int64) bool {
	held := v.heldBy(t)
	i := slices.Index(held, entry)
	if i < 0 {
		return false
	}
	marks := v.marksOf(t)
	if v.olds {
		// An RUnlock releases the read lock that the actor took last.
		for j := i + 1; j < len(held); j++ {
			if held[j] == entry {
				i = j
			}
		}
	}
	// pack copies held, so the edit can use a stack buffer.
	var buf [8]int64
	held = slices.Delete(append(buf[:0], held...), i, i+1)
	if v.olds {
		held = append(append(held, marks[:i]...), marks[i+1:]...)
	}
	t.held = 0
	if len(held) > 0 {
		t.held = v.pack(held...)
	}
	return true
}

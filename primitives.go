package schedtest

// RWLockState is a copyable, writer-preferring lock for generated plans.
// Each writer announces its intent before competing for exclusive access.
// A pending writer also blocks readers that began waiting while an earlier
// writer held the lock, which sync.RWMutex would admit first. A waiting
// reader has done nothing visible, so a schedule where it arrives after
// the writer reaches the same outcomes.
type RWLockState struct {
	Readers, Pending int
	Writing          bool
}

// Request announces a waiting writer and blocks new readers until all writers
// finish.
func (l *RWLockState) Request() { l.Pending++ }

// CanWrite returns one if a pending writer can take the lock and zero
// otherwise.
func (l RWLockState) CanWrite() int {
	if !l.Writing && l.Readers == 0 && l.Pending > 0 {
		return 1
	}
	return 0
}

// CanRead returns one if no writer holds or is waiting for the lock and zero
// otherwise.
func (l RWLockState) CanRead() int {
	if !l.Writing && l.Pending == 0 {
		return 1
	}
	return 0
}

// AcquireWrite claims the lock for one pending writer. It panics if CanWrite
// returns zero.
func (l *RWLockState) AcquireWrite() {
	if l.CanWrite() == 0 {
		panic("blocked writer")
	}
	l.Pending--
	l.Writing = true
}

// RLock acquires a read lock. It panics if a writer holds or wants the lock.
func (l *RWLockState) RLock() {
	if l.CanRead() == 0 {
		panic("blocked reader")
	}
	l.Readers++
}

// Unlock releases the write lock and panics if no writer holds it.
func (l *RWLockState) Unlock() {
	if !l.Writing {
		panic("sync: Unlock of unlocked RWMutex")
	}
	l.Writing = false
}

// RUnlock releases one read lock and panics if there are no readers.
func (l *RWLockState) RUnlock() {
	if l.Readers == 0 {
		panic("sync: RUnlock of unlocked RWMutex")
	}
	l.Readers--
}

// TryLock takes the write lock if no reader or writer holds it and no
// writer waits for it, and reports whether it did.
func (l *RWLockState) TryLock() bool {
	if l.Writing || l.Readers > 0 || l.Pending > 0 {
		return false
	}
	l.Writing = true
	return true
}

// TryRLock takes a read lock if no writer holds or wants the lock, and
// reports whether it did.
func (l *RWLockState) TryRLock() bool {
	if l.CanRead() == 0 {
		return false
	}
	l.Readers++
	return true
}

// CounterState models one generation of a WaitGroup.
type CounterState int32

// Add adds delta to the number of outstanding tasks and panics if the count
// goes negative. Like sync.WaitGroup it keeps the low 32 bits of the sum, so
// a count above the maximum of an int32 is negative.
func (n *CounterState) Add(delta int) {
	*n += CounterState(delta)
	if *n < 0 {
		panic("sync: negative WaitGroup counter")
	}
}

// Done marks one task complete.
func (n *CounterState) Done() { n.Add(-1) }

// Ready returns one when all tasks have finished and zero otherwise.
func (n CounterState) Ready() int {
	if n == 0 {
		return 1
	}
	return 0
}

// AtomicState implements one sequentially consistent scheduler operation
// at a time. Never use these values for communication between goroutines.
type AtomicState[Value comparable] struct{ Value Value }

// Load returns the current value in the modeled state.
func (a AtomicState[Value]) Load() Value { return a.Value }

// Store replaces the modeled value with v.
func (a *AtomicState[Value]) Store(v Value) { a.Value = v }

// Swap stores v and returns the previous value.
func (a *AtomicState[Value]) Swap(v Value) Value { old := a.Value; a.Value = v; return old }

// CompareAndSwap stores next only if the current value equals old and reports
// whether it did so.
func (a *AtomicState[Value]) CompareAndSwap(old, next Value) bool {
	if a.Value != old {
		return false
	}
	a.Value = next
	return true
}

// OnceResult models a function from sync.OnceValue or OnceValues: whether
// it ran and the results it returned. OnceValue leaves W empty.
type OnceResult[T, U any] struct {
	Done bool
	V    T
	W    U
}

// CounterValue models a sync.Counter. Each operation is one scheduler
// step, like the atomic types.
type CounterValue[Int int64 | uint64] struct{ N Int }

// Add adds delta to the counter.
func (c *CounterValue[Int]) Add(delta Int) { c.N += delta }

// Value returns the counter.
func (c CounterValue[Int]) Value() Int { return c.N }

// AtomicInteger adds arithmetic and bitwise operations to the modeled atomic
// value.
type AtomicInteger[Int int32 | int64 | uint32 | uint64 | uintptr] struct{ AtomicState[Int] }

// Add adds delta and returns the new value.
func (a *AtomicInteger[Int]) Add(delta Int) Int { a.Value += delta; return a.Value }

// And clears bits outside mask and returns the previous value.
func (a *AtomicInteger[Int]) And(mask Int) Int { old := a.Value; a.Value &= mask; return old }

// Or sets the bits in mask and returns the previous value.
func (a *AtomicInteger[Int]) Or(mask Int) Int { old := a.Value; a.Value |= mask; return old }

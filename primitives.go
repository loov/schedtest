package schedtest

// RWLockState is a copyable, writer-preferring lock for generated plans.
// Each writer announces its intent before competing for exclusive access.
type RWLockState struct {
	Readers, Pending int
	Writing          bool
}

func (l *RWLockState) Request() { l.Pending++ }

func (l RWLockState) CanWrite() int {
	if !l.Writing && l.Readers == 0 && l.Pending > 0 {
		return 1
	}
	return 0
}

func (l RWLockState) CanRead() int {
	if !l.Writing && l.Pending == 0 {
		return 1
	}
	return 0
}

func (l *RWLockState) AcquireWrite() {
	if l.CanWrite() == 0 {
		panic("blocked writer")
	}
	l.Pending--
	l.Writing = true
}

func (l *RWLockState) RLock() {
	if l.CanRead() == 0 {
		panic("blocked reader")
	}
	l.Readers++
}

func (l *RWLockState) Unlock() {
	if !l.Writing {
		panic("unlock of unlocked RWMutex")
	}
	l.Writing = false
}

func (l *RWLockState) RUnlock() {
	if l.Readers == 0 {
		panic("RUnlock of unlocked RWMutex")
	}
	l.Readers--
}

// CounterState models one generation of a WaitGroup.
type CounterState int

func (n *CounterState) Add(delta int) {
	*n += CounterState(delta)
	if *n < 0 {
		panic("negative WaitGroup counter")
	}
}

func (n *CounterState) Done() { n.Add(-1) }

func (n CounterState) Ready() int {
	if n == 0 {
		return 1
	}
	return 0
}

// AtomicState implements one sequentially consistent scheduler operation
// at a time. Never use these values for communication between goroutines.
type AtomicState[Value comparable] struct{ Value Value }

func (a AtomicState[Value]) Load() Value { return a.Value }

func (a *AtomicState[Value]) Store(v Value) { a.Value = v }

func (a *AtomicState[Value]) Swap(v Value) Value { old := a.Value; a.Value = v; return old }

func (a *AtomicState[Value]) CompareAndSwap(old, next Value) bool {
	if a.Value != old {
		return false
	}
	a.Value = next
	return true
}

type AtomicInteger[Int int32 | int64 | uint32 | uint64 | uintptr] struct{ AtomicState[Int] }

func (a *AtomicInteger[Int]) Add(delta Int) Int { a.Value += delta; return a.Value }

func (a *AtomicInteger[Int]) And(mask Int) Int { old := a.Value; a.Value &= mask; return old }

func (a *AtomicInteger[Int]) Or(mask Int) Int { old := a.Value; a.Value |= mask; return old }

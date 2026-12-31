package schedtest

import (
	"iter"
	"slices"

	"github.com/loov/schedtest/internal/modelruntime"
	"golang.org/x/tools/go/ssa"
)

// Negative variant counts mark operations whose readiness depends on the
// current state. Guards keep the object's address in the mutex slot.
// Channel operations read their operands from the parked frame instead. An
// actor that has delivered or a later one runs its instruction from the start.
const (
	readLock = -1 - iota
	writeLock
	onceDo
	groupWait
	communication
	foreignRead
	delivered
	writerArrived
	writerHolding   // holds the writer mutex before announcing to readers
	writerReleasing // allows readers again but still holds the writer mutex
	directiveLock
	directiveRLock
)

// ready checks whether the actor's pending synchronization operation can
// proceed.
func (s *image) ready(t *thread) bool {
	state := s.load(t.mutex)
	switch t.variants {
	case foreignRead, writerHolding, writerReleasing:
		return true
	case readLock, writerArrived:
		// A writer announces itself to readers only after acquiring
		// Go's writer mutex. No other writer can announce or pass it.
		return state >= 0 && !s.writerParked(t.mutex, t.variants == writerArrived)
	case directiveRLock:
		return state >= 0
	case onceDo:
		return state != 1
	default:
		return state == 0
	}
}

// guard parks before a guarded operation and rejects attempts to block during
// setup. Taking a lock or passing a Once does not count as an act. Nobody
// else can take what the actor holds from then on, so the step could as
// well start later. WaitGroup.Wait holds nothing, and another actor can
// raise the counter again before the actor's next operation.
func (v *executor) guard(how behavior, addr int64, name string, guard int) bool {
	if addr == 0 {
		panic(nilDereference)
	}
	if addr < 0 || addr >= stackBase {
		panic(modelruntime.Limitation("internal error: expected shared synchronization object"))
	}
	if how == runs {
		if !v.ready(&thread{mutex: addr, variants: guard}) {
			panic("blocked " + name + " during setup")
		}
		return false
	}
	// A writer queues in a step of its own. Go can preempt it between its
	// earlier writes and Lock, so readers that see those writes can still
	// take the lock first.
	if guard == writeLock {
		switch v.t.variants {
		case writerHolding:
			// Announce the writer to readers below.
		case writerArrived:
			if v.tryWriter {
				v.parkWriter(addr, writerHolding)
				return true
			}
		default:
			if v.park(name, writerArrived) {
				v.t.mutex = addr
				return true
			}
			v.acted = false
			return false
		}
	}
	// A writer that finds no readers takes the lock in the same step
	// as its announcement. A reader parked at the free lock does not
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

// restart is the actor at the start of a directive that may take a lock.
type restart struct {
	frame       frame
	regs, stack []int64
}

// saveRestart keeps the actor for waitLock. The directive runs in the top frame
// and above it, so the frames below stay as they are.
func (v *executor) saveRestart() {
	v.restart = nil
	if f := v.t.top(); v.outer == inActor && f.ops[f.pc].locks {
		v.restart = &restart{*f, slices.Clone(f.regs), slices.Clone(v.t.stack)}
	}
}

// waitLock runs a Lock or RLock in a directive. It takes nothing, so it only
// has to see what the lock guards whole. If another actor holds the lock, the
// actor goes back to the start of the directive and parks there until the lock
// is free, and waitLock reports true. All that the directive read counts for
// partial order. What it allocated is garbage.
//
// The directive ignores a lock that its actor holds in any mode. Nobody else
// can write what the lock guards then. It does not wait for a queued writer
// either, which has changed nothing yet.
func (v *executor) waitLock(addr int64, mode int) bool {
	if v.outer == inSetup {
		return false // no actor runs yet
	}
	if own := v.ownLocks(); slices.Contains(own, addr) || slices.Contains(own, -addr) {
		return false
	}
	v.Load(addr)
	if v.ready(&thread{mutex: addr, variants: mode}) {
		// The program would release the lock again, which is an act.
		v.act()
		return false
	}
	if v.outer == inProbe {
		return true // Can reports false, as for a lock of the program
	}
	r, t := v.restart, v.t
	if r == nil {
		panic(modelruntime.Limitation("internal error: unexpected lock in a contract"))
	}
	t.frames = t.frames[:v.contractDepth]
	f := t.top()
	regs := f.regs
	*f = r.frame
	f.regs = regs
	copy(regs, r.regs)
	t.stack = append(t.stack[:0], r.stack...)
	v.endContract(true)
	t.gate, t.variants, t.mutex = "contract lock", mode, addr
	return true
}

// inDirective reports whether the actor waits for a lock in a directive.
func (t *thread) inDirective() bool { return t.variants <= directiveLock }

// blockedByDirectives reports which actors wait in a directive or only for
// actors that do, directly or through others.
func (s *image) blockedByDirectives() []bool {
	var caused []bool
	for i := range s.actors {
		if t := &s.actors[i]; len(t.frames) > 0 && t.inDirective() {
			if caused == nil {
				caused = make([]bool, len(s.actors))
			}
			caused[i] = true
		}
	}
	if caused == nil {
		return nil
	}
	for changed := true; changed; {
		changed = false
		for i := range s.actors {
			t := &s.actors[i]
			if caused[i] || len(t.frames) == 0 {
				continue
			}
			blockers := s.blockers(t)
			caused[i] = len(blockers) > 0 && !slices.ContainsFunc(blockers, func(j int) bool { return !caused[j] })
			changed = changed || caused[i]
		}
	}
	return caused
}

// blockers returns the actors that have to go on before t gets the lock that it
// waits for. It returns none if t waits for something else, or for a read lock
// that no running actor holds, which stays taken.
func (s *image) blockers(t *thread) (ids []int) {
	if t.mutex == 0 || t.waiting() {
		return nil
	}
	readers := s.load(t.mutex)
	queued, shared := (t.variants == readLock || t.variants == writerArrived) && readers >= 0, false
	for i := range s.actors {
		other := &s.actors[i]
		held := s.heldBy(other)
		for _, entry := range held {
			if entry == -t.mutex {
				readers, shared = readers-1, true
			}
		}
		switch {
		case queued:
			if other.blocksRW(t.mutex, t.variants == writerArrived) {
				ids = append(ids, i)
			}
		case slices.Contains(held, t.mutex) || slices.Contains(held, -t.mutex):
			ids = append(ids, i)
		}
	}
	if shared && !queued && readers > 0 {
		return nil
	}
	return ids
}

// holder returns an actor that holds the lock at addr, or -1.
func (s *image) holder(addr int64) int {
	return slices.IndexFunc(s.actors, func(t thread) bool {
		held := s.heldBy(&t)
		return slices.Contains(held, addr) || slices.Contains(held, -addr)
	})
}

// A writer in Lock or TryLock takes the writer mutex before checking
// the reader count. Unlock gives readers access before releasing it.
func (t *thread) blocksRW(addr int64, write bool) bool {
	return t.mutex == addr && (t.variants == writeLock ||
		write && (t.variants == writerHolding || t.variants == writerReleasing))
}

func (s *image) writerParked(addr int64, write bool) bool {
	for i := range s.actors {
		if s.actors[i].blocksRW(addr, write) {
			return true
		}
	}
	return false
}

func (v *executor) parkWriter(addr int64, phase int) {
	v.t.gate, v.t.variants, v.t.mutex = "RWMutex.writer", phase, addr
	if v.tracking != nil {
		v.tracking.Write |= resourceBit(addr)
	}
}

// A try-lock reads other actors' continuations, outside the words
// that the transition cache checks before reusing a result.
func (v *executor) writerBusy(addr int64, write bool) bool {
	if v.work != nil {
		v.work.record = nil
	}
	if v.tracking != nil {
		v.tracking.Read |= resourceBit(addr)
	}
	return v.writerParked(addr, write)
}

// tryRWMutex reports whether Lock or RLock of the RWMutex at addr would not
// block, and takes it then if take is set.
// A queued writer holds Go's writer mutex and has announced itself to
// readers, so it makes both attempts fail even while the lock is free.
func (v *executor) tryRWMutex(addr int64, write, take bool) bool {
	n := v.Load(addr)
	if n < 0 || write && n != 0 || v.writerBusy(addr, write) {
		return false
	}
	if !take {
		return true
	}
	if write {
		v.Store(addr, -1)
		v.note("lock", addr)
		v.holdTried(addr)
	} else {
		v.Store(addr, n+1)
		v.note("rlock", addr)
		v.holdTried(-addr)
	}
	return true
}

func (v *executor) tryWrite(how behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	addr := a[0]
	if how != parks {
		return boolWord(v.tryRWMutex(addr, true, how != peeks)), finished
	}
	switch v.t.variants {
	case writerReleasing:
		v.releaseWriter(addr)
		return 0, finished
	case writerHolding:
		v.t.variants = 0
		if v.Load(addr) == 0 {
			v.Store(addr, -1)
			v.note("lock", addr)
			v.holdTried(addr)
			return 1, finished
		}
		// A failed reader-count CAS still has to release the mutex.
		v.parkWriter(addr, writerReleasing)
	default:
		if v.park("try lock", 1) {
			return 0, stopped
		}
		if v.Load(addr) < 0 || v.writerBusy(addr, true) {
			return 0, finished
		}
		v.parkWriter(addr, writerHolding)
	}
	return 0, stopped
}

func (v *executor) releaseWriter(addr int64) {
	v.t.variants = 0
	v.act()
	if v.tracking != nil {
		v.tracking.Write |= resourceBit(addr)
	}
}

func (v *executor) unlockWrite(how behavior, a words) bool {
	addr := notNil(a[0])
	if how == skips {
		return false
	}
	if v.t.variants == writerReleasing {
		v.releaseWriter(addr)
		return false
	}
	if v.Load(addr) != -1 {
		panic(fatalUnlock("sync: Unlock of unlocked RWMutex"))
	}
	v.Store(addr, 0)
	v.note("unlock", addr)
	v.drop(addr)
	if v.tryWriter && v.mode == inActor {
		v.parkWriter(addr, writerReleasing)
		return true
	}
	return false
}

// readOwners yields one choice per reader, including a single anonymous
// choice for locks outside the current actors. With no readers the
// operation still runs so that the model reports the invalid unlock.
func (s *image) readOwners(addr int64) iter.Seq[int] {
	return func(yield func(int) bool) {
		n := s.load(addr)
		if n <= 0 {
			yield(-1)
			return
		}
		for i := range s.actors {
			found := false
			for _, entry := range s.heldBy(&s.actors[i]) {
				if entry == -addr {
					n--
					found = true
				}
			}
			if found && !yield(i) {
				return
			}
		}
		if n > 0 {
			yield(-1)
		}
	}
}

func (v *executor) unlockRead(how behavior, a words) bool {
	addr := notNil(a[0])
	if how == skips {
		return false
	}
	n := v.Load(addr)
	if v.holders && v.mode == inActor && (v.resuming || n > 1 && !slices.Contains(v.heldBy(v.t), -addr)) {
		if v.park("RWMutex.RUnlock", foreignRead) {
			v.t.mutex = addr
			return true
		}
		v.foreignRelease()
		skip := v.variant
		for i := range v.readOwners(addr) {
			if skip == 0 {
				if i >= 0 {
					v.release1(&v.actors[i], -addr)
				}
				break
			}
			skip--
		}
	} else if n > 0 {
		v.drop(-addr)
	}
	if n <= 0 {
		panic(fatalUnlock("sync: RUnlock of unlocked RWMutex"))
	}
	v.Store(addr, n-1)
	v.note("runlock", addr)
	return false
}

func (v *executor) lockWrite(how behavior, addr int64) bool {
	if v.guard(how, addr, "RWMutex.Lock", writeLock) {
		return true
	}
	v.Store(addr, -1)
	v.note("lock", addr)
	v.hold(addr)
	return false
}

func (v *executor) lockRead(how behavior, addr int64) bool {
	if v.guard(how, addr, "RWMutex.RLock", readLock) {
		return true
	}
	v.Store(addr, v.Load(addr)+1)
	v.note("rlock", addr)
	v.hold(-addr)
	return false
}

// tryMutex reports whether the mutex at addr is free, and takes it then if take
// is set.
func (v *executor) tryMutex(addr int64, take bool) bool {
	if v.Load(addr) != 0 {
		return false
	}
	if take {
		v.Store(addr, 1)
		v.note("lock", addr)
		v.holdTried(addr)
	}
	return true
}

// once runs Once.Do. The word is 1 while the function runs and 2 after it, see
// pop and unwind.
func (v *executor) once(how behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	if v.mode == inContract && v.Load(a[0]) == 2 {
		return 0, finished
	}
	if v.guard(how, a[0], "Once.Do", onceDo) {
		return 0, stopped
	}
	if v.Load(a[0]) != 0 {
		return 0, finished
	}
	if a[1] == 0 {
		// Do counts the call of a nil function as done.
		v.act()
		v.Store(a[0], 2)
		panic(nilDereference)
	}
	v.Store(a[0], 1)
	v.invoke(a[1])
	return 0, entered
}

func (v *executor) groupGo(_ behavior, _ *ssa.CallCommon, a words) (int64, outcome) {
	v.add(a[0], 1)
	if a[1] == 0 {
		v.goBuiltin(a[0])
	} else {
		v.spawn(a[1], nil, a[0])
	}
	return 0, spawned
}

// add applies a WaitGroup delta and rejects a negative counter. It does
// not detect Go's two other misuse panics. A Wait that the counter
// released at zero panics if the counter is positive again when it runs,
// and an Add panics if it raises the counter from zero before the Add that
// reached zero has cleared the number of waiters.
//
// The word holds only the counter, so a parked Wait cannot tell a release
// followed by an Add from a counter that never reached zero. It keeps
// waiting. Marking the released actors here would make arriving at Wait
// depend on the counter, which partial order does not see, and change
// actors that a cached step does not restore. CounterState also keeps
// only the counter, without the waiters. An Add that comes
// before a Wait has looked at the counter is not a panic in Go, so the
// check cannot simply reject an Add from zero while an actor is at Wait.
func (v *executor) add(addr, delta int64) {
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
	return s.values[t.held]
}

// ownLocks returns the locks the current actor holds, for a check whose
// outcome depends on them. The check counts as a read of heldLocks, which
// only the release of another actor's lock writes.
func (v *executor) ownLocks() []int64 {
	v.trackRead(heldLocks)
	return v.heldBy(v.t)
}

// hold records that the current actor took a lock. entry is the address
// of a mutex or write lock, or the negated address of a read lock.
func (v *executor) hold(entry int64) {
	v.holdTried(entry)
	if v.holders {
		v.checkLockOrder(entry)
	}
}

// holdTried is hold for a lock taken by TryLock. It never blocks, so it
// cannot deadlock and may break the lock order.
func (v *executor) holdTried(entry int64) {
	v.acted = v.acted || v.tryLocks
	if v.holders {
		// pack copies held, so it can use a stack buffer.
		var buf [16]int64
		v.t.held = v.pack(append(append(buf[:0], v.heldBy(v.t)...), entry)...)
	}
}

// drop records a release and counts it as an act. In a contract nothing is
// released, so Unlock and RUnlock do not count there. Go lets another
// goroutine unlock a mutex, so a lock the current actor does not hold is taken
// from its holder.
func (v *executor) drop(entry int64) {
	v.acted = true
	if !v.holders || v.release1(v.t, entry) {
		return
	}
	v.foreignRelease()
	for i := range v.actors {
		if v.release1(&v.actors[i], entry) {
			return
		}
	}
}

func (v *executor) foreignRelease() {
	v.trackWrite(heldLocks)
	// The step depends on the locks other actors hold, and a cached step
	// restores only its own actor. Not finding a holder counts as well.
	if v.work != nil {
		v.work.record = nil
	}
}

// release1 removes one held entry from t and reports whether it found it.
func (v *executor) release1(t *thread, entry int64) bool {
	held := v.heldBy(t)
	i := slices.Index(held, entry)
	if i < 0 {
		return false
	}
	// pack copies held, so the edit can use a stack buffer.
	var buf [8]int64
	held = slices.Delete(append(buf[:0], held...), i, i+1)
	t.held = 0
	if len(held) > 0 {
		t.held = v.pack(held...)
	}
	return true
}

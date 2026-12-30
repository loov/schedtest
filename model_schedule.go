package schedtest

import (
	"iter"
	"math"
	"slices"
	"strings"
	"time"
)

// A machine needs a fixed actor count. Reserve slots for outstanding
// callbacks, including callbacks still running when their timer is reset.
const callbackSlots = 4
const clockBit uint64 = 1 << 63

// timer records a pending clock or context notification and its delivery
// target.
type timer struct{ callback, due, handle, period, ctx int64 }

// freeCallback is the slot that the next timer dispatch will start.
func (s *image) freeCallback() int {
	first := len(s.entryLabels) + s.children
	for i := first; i < first+callbackSlots; i++ {
		if len(s.actors[i].frames) == 0 {
			return i
		}
	}
	return -1
}

// expire processes deadlines, deliveries and callbacks due at the current
// logical time. No actor starts these callbacks, so a failure to start one
// has no site.
func (s *image) expire(root, dispatch int64) {
	if len(s.timers) == 0 && s.contextRoot == 0 {
		return
	}
	defer func() {
		switch e := recover().(type) {
		case nil:
		case string:
			s.failure = e
		case limitation:
			s.limit(string(e))
		default:
			panic(e)
		}
	}()
	v := Executor{image: s}
	if root != 0 {
		v.propagate(root, true)
	} else {
		v.expireContexts()
	}
	for i := range s.timers {
		tm := &s.timers[i]
		if tm.due == 0 || tm.due > s.now {
			continue
		}
		if tm.callback == 0 {
			v.deliverTimer(tm)
			continue
		}
		// Stop and Reset can still win when an actor arms a callback
		// for the current tick. A clock advance dispatches all it reaches.
		if s.dispatchTimers && dispatch >= 0 && tm.handle != dispatch {
			continue
		}
		tm.due = 0
		if tm.callback == nilFunc {
			panic("go of nil func value")
		}
		index := s.freeCallback()
		if index < 0 {
			panic(limitation("too many simultaneous timer callbacks"))
		}
		if s.tracking != nil {
			s.tracking.Unknown = true
		}
		s.log.start(index)
		v := Executor{image: s, t: &s.actors[index]}
		v.t.gate = "timer"
		v.t.variants = 1
		v.invoke(tm.callback)
	}
}

// deliverTimer makes a due timer channel readable and advances a ticker.
func (v *Executor) deliverTimer(tm *timer) {
	ch := v.load(tm.handle + timerDelivery)
	if v.load(ch+2) == 0 {
		v.Store(ch+2, 1)
		v.Store(ch+3, timeAt(tm.due))
	}
	if tm.period == 0 || v.now == lastClock {
		tm.due = 0
	} else {
		// late is less than a period, so only the deadline can overflow.
		late := (v.now - tm.due) % tm.period
		tm.due = v.deadline(tm.period - late)
	}
}

// arm sets the deadline of a new or reset timer. Setup can poll a channel
// before the scheduler gets its first chance to expire timers.
func (v *Executor) arm(tm *timer, d int64) {
	tm.due = v.deadline(d)
	if d <= 0 && tm.callback == 0 && v.runsIn(inSetup) {
		v.deliverTimer(tm)
	}
}

// deadline converts a relative duration to a deadline on the model clock.
// Like Go, it caps a deadline that the clock cannot hold.
func (s *image) deadline(d int64) int64 {
	if d <= 0 {
		return s.now
	}
	if d > lastClock-s.now {
		return lastClock
	}
	return s.now + d
}

// A Time word counts nanoseconds either side of Go's zero Time or
// around the logical clock, two thousand years later. Reserve the top
// words for interned times beyond the clock. Comparing those IDs would
// order times by the order in which the actors computed them.
const (
	timeSplit = 1<<58 - 1 // nine years
	timeEpoch = timeSplit * 2
	lastTime  = math.MaxInt64 - 1<<32
	lastClock = lastTime - timeEpoch
)

func timeAt(clock int64) int64 {
	return min(clock, lastClock) + timeEpoch
}

// instant decodes a time in the clock region, including instants
// beyond the last tick that still take part in time arithmetic.
func (p *modelExecution) instant(t int64) uint64 {
	if t > lastTime {
		return uint64(p.values[t-lastTime][0])
	}
	return uint64(t)
}

func (p *modelExecution) addTime(t, d int64) int64 {
	if t < timeSplit {
		if sum := t + d; sum < timeSplit && (sum < t) == (d < 0) {
			return sum
		}
	} else {
		before := p.instant(t)
		sum := before + uint64(d)
		if sum >= timeSplit && (sum < before) == (d < 0) {
			if sum <= lastTime {
				return int64(sum)
			}
			if id := p.pack(int64(sum)); id <= math.MaxInt64-lastTime {
				return lastTime + id
			}
		}
	}
	panic(limitation("time.Time.Add leaves the years the model can represent"))
}

// subTime saturates only the difference, including when the operands
// lie on opposite sides of the gap between zero and the clock.
func (p *modelExecution) subTime(t, u int64) int64 {
	if t >= timeSplit && u >= timeSplit {
		a, b := p.instant(t), p.instant(u)
		if a > b && a-b > math.MaxInt64 {
			return math.MaxInt64
		}
		if b > a && b-a > math.MaxInt64 {
			return math.MinInt64
		}
		return int64(a - b)
	}
	d := t - u
	if t >= timeSplit || t > u && d < 0 {
		return math.MaxInt64
	}
	if u >= timeSplit || t < u && d > 0 {
		return math.MinInt64
	}
	return d
}

// changeTimer runs Stop or Reset of a timer or ticker, with the duration d for
// Reset, and reports whether it was still active.
func (v *Executor) changeTimer(name string, handle, d int64) int64 {
	if name == "time.Ticker.Reset" && d <= 0 {
		panic(libraryPanic("non-positive interval for Ticker.Reset"))
	}
	tm := v.findTimer(handle)
	init := v.Load(handle + timerInit)
	if init == 0 || tm == nil || timerSelf && init != handle {
		kind, method, _ := strings.Cut(strings.TrimPrefix(name, "time."), ".")
		if init != 0 && !timerSelf {
			panic(limitation("operation on a copied time." + kind))
		}
		if name == "time.Ticker.Stop" {
			// Go tolerates this one.
			return 0
		}
		if init != 0 {
			panic(libraryPanic("time: " + method + " called on copied " + kind))
		}
		panic(libraryPanic("time: " + method + " called on uninitialized " + kind))
	}
	active := tm.due != 0
	// Stop and Reset discard an undelivered value.
	if tm.callback == 0 {
		ch := v.Load(tm.handle + timerDelivery)
		if v.Load(ch+2) != 0 {
			active = true
		}
		v.Store(ch+2, 0)
		v.Store(ch+3, 0)
	}
	tm.due = 0
	if name == "time.Ticker.Reset" {
		tm.period = d
	}
	if name == "time.Timer.Reset" || name == "time.Ticker.Reset" {
		v.arm(tm, d)
	}
	return boolWord(active)
}

// delay returns the wait until the next relevant clock event, or zero if none
// remains.
func (s *image) delay() time.Duration {
	var d int64
	if s.contextRoot != 0 {
		for a := s.load(s.contextRoot); a != 0; a = s.load(a + ctxNext) {
			due := min(s.load(a+ctxDeadline), lastTime)
			if now := timeAt(s.now); due > now && s.load(a+ctxErr) == 0 && (d == 0 || due-now < d) {
				d = due - now
			}
		}
	}
	for _, tm := range s.timers {
		if tm.period > 0 {
			ch := s.load(tm.handle + timerDelivery)
			if s.load(ch+2) != 0 || !s.tickerNeeded(ch) {
				continue
			}
		}
		if tm.due != 0 && tm.due <= s.now {
			return 0 // dispatch the pending callback before advancing time
		}
		if tm.due != 0 && (d == 0 || tm.due-s.now < d) {
			d = tm.due - s.now
		}
	}
	for _, t := range s.actors {
		if t.wake > s.now && (d == 0 || t.wake-s.now < d) {
			d = t.wake - s.now
		}
	}
	// The gap before Stop and Reset is for other actors. A timer that an
	// actor sets and stops in one go does not expire in between, as on the
	// native runner.
	if d != 0 && slices.ContainsFunc(s.actors, timerGap) {
		return 0
	}
	return time.Duration(d)
}

// timerGap reports whether an actor is at the gap before a call that stops
// or resets a timer or stops a context callback.
func timerGap(t thread) bool {
	return t.variants == delivered && t.stopsTimer
}

func (s *image) propagationActor(id int) bool {
	return s.contexts && s.timed && id == len(s.actors)-1
}

func (s *image) pendingCallbacks(yield func(timer) bool) {
	for _, tm := range s.timers {
		if tm.callback != 0 && tm.due == s.now && !yield(tm) {
			return
		}
	}
}

// clockWork gives each unfinished deadline walk and each immediate timer
// a scheduling choice. Their actors have no frames of their own.
func (s *image) clockWork(id int) (string, iter.Seq[int64]) {
	if s.propagationActor(id) {
		return "context propagation", s.deadlineRoots
	}
	if s.dispatchTimers && id == len(s.entryLabels)+s.children+callbackSlots {
		return "timer dispatch", func(yield func(int64) bool) {
			for tm := range s.pendingCallbacks {
				if !yield(tm.handle) {
					return
				}
			}
		}
	}
	return "", nil
}

// Keep the iterator captures off the ordinary actor path. Capturing
// the Resume choice here would allocate it on every step.
func clockChoice(choices iter.Seq[int64], variant int) int64 {
	for handle := range choices {
		if variant == 0 {
			return handle
		}
		variant--
	}
	return 0
}

// offer returns the actor's current gate and the number of enabled choices.
func (s *image) offer(id int) (string, int) {
	if name, work := s.clockWork(id); work != nil {
		n := 0
		for range work {
			n++
		}
		if n != 0 {
			return name, n
		}
	}
	t := &s.actors[id]
	if len(t.frames) == 0 {
		return "", 0
	}
	if t.wake > s.now {
		return "sleep", 0
	}
	// Labels of disabled actors are never chosen. Keep them constant so
	// polling offers does not format a string per blocked actor.
	if t.waiting() {
		return "Cond.Wait", 0
	}
	if t.variants == communication {
		var buf [4]transfer
		return t.gate, len(s.parked(t).transfers(buf[:0]))
	}
	if t.variants == foreignRead {
		// Other actors can take or release read locks after this one parks.
		n := 0
		for range s.readOwners(t.mutex) {
			n++
		}
		return t.gate, n
	}
	if t.variants == delivered {
		return t.gate, 1
	}
	if t.variants < 0 && t.mutex != 0 {
		return t.gate, int(boolWord(s.ready(t)))
	}
	if t.mutex != 0 && s.load(t.mutex) != 0 {
		return "Mutex.Lock", 0
	}
	// Signal need not hold the lock. Other actors may have woken
	// existing waiters or started waiting since this actor parked.
	if t.signal != 0 {
		n := 0
		for range s.signalChoices(t.signal) {
			n++
		}
		return t.gate, n
	}
	// Group members share an internal gate so their frames can
	// compare equal. Offer the numbered name used by scripts and Go.
	if !t.started && id < len(s.entryLabels) {
		return s.entryLabels[id], t.variants
	}
	return t.gate, t.variants
}

// signalChoices yields the actor that each Signal variant can wake.
// A ticket left by a failed Wait takes precedence over live waiters.
func (s *image) signalChoices(addr int64) func(func(int) bool) {
	return func(yield func(int) bool) {
		found := false
		if addr < stackBase && s.load(addr+condSkipped) == 0 {
			for i := range s.actors {
				if s.actors[i].cond == addr {
					found = true
					if !yield(i) {
						return
					}
				}
			}
		}
		if !found {
			yield(-1)
		}
	}
}

// advance applies one scheduling choice without a reusable workspace.
func (s *image) advance(c Choice) { s.advanceWith(c, nil) }

// advanceWith resumes the selected actor or advances logical time, reusing w
// when available.
func (s *image) advanceWith(c Choice, w *workspace) {
	var root, dispatch int64
	if c.Actor < 0 {
		s.now += int64(c.Delay)
		dispatch = -1
	} else if _, choices := s.clockWork(c.Actor); choices != nil {
		handle := clockChoice(choices, c.Variant)
		if s.propagationActor(c.Actor) {
			root = handle
		} else {
			dispatch = handle
		}
	} else {
		t := &s.actors[c.Actor]
		var v *Executor
		if w != nil {
			v = &w.executor
		} else {
			v = new(Executor)
		}
		*v = Executor{image: s, t: t, variant: int64(c.Variant), work: w}
		builtin := t.builtin
		v.resuming, v.resumes = t.started && t.variants > delivered, t.gate
		t.wake = 0
		t.started = true
		t.gate, t.stopsTimer, t.mutex, t.signal = "", false, 0, 0
		switch t.variants {
		case writerArrived, writerHolding, writerReleasing:
			// The writer must resume at the same phase of the call.
		default:
			t.variants = 0
		}
		if builtin {
			v.runBuiltin()
		} else {
			v.run()
			if v.resuming && s.failure == "" {
				s.limit("internal error: nothing resumed from " + v.resumes)
			}
		}
		if len(t.frames) == 0 {
			if t.cond != 0 && s.failure == "" {
				// Go keeps the actor on the wait list, where it uses up
				// a Signal.
				s.limit("an actor ended in the Locker.Unlock of Cond.Wait")
			}
			if t.join != 0 {
				// WaitGroup.Go releases its counter when the function
				// returns. An extra Done makes that release panic.
				t.gate = "WaitGroup.Go"
				func() {
					defer v.recoverFailure(nil)
					v.add(t.join, -1)
				}()
			}
			if s.tracking != nil && t.held != 0 {
				// Exiting makes this reader anonymous. The count stays
				// put, but a parked RUnlock may lose or renumber a
				// choice. Order the exit against reads of each lock.
				for _, entry := range s.heldBy(t) {
					if entry < 0 {
						s.trackWrite(-entry)
					}
				}
			}
			*t = thread{}
		}
	}
	if s.scratchWords != nil {
		s.resetScratch()
	}
	// The actor failed before anything that is due now could start.
	if s.failure == "" {
		s.expire(root, dispatch)
	}
	if s.failure != "" {
		return
	}
	// Invariant reads stay in the stepping actor's access set. Order
	// reductions need them to keep both orders of steps that commute on
	// memory but pass through different states for the invariant. The
	// replay history leaves them out, since the actor did not read them.
	log := s.log
	s.log = nil
	defer func() { s.log = log }()
	for i, fn := range s.checks {
		v := Executor{image: s, t: &thread{gate: s.checkSites[i]}, mode: inInvariant}
		v.runCallback(fn)
		if s.failure != "" {
			return
		}
		if v.result == 0 {
			s.violation = true
			s.failure = s.checkSites[i]
			return
		}
	}
	s.checkTypes()
}

// checkTypes runs the type invariants of the values that are at rest, until
// one fails.
func (s *image) checkTypes() {
	for _, c := range s.typeChecks {
		if !s.atRest(c) {
			continue
		}
		v := Executor{image: s, t: new(thread), mode: inInvariant}
		v.invoke(v.pack(c.fn), c.addr)
		v.run()
		if s.failure != "" {
			s.failure += ", for " + s.resource(c.addr)
			return
		}
	}
}

// nativeStep identifies suspension points shared with native Go, starting with
// actor registration and continuing at Step and Choose calls.
func (p *modelExecution) nativeStep(state ModelState, id int) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := &p.view(state).actors[id]
	if id >= len(p.entryLabels) {
		return "", false
	}
	if !t.started {
		return p.entryLabels[id], true
	}
	if t.variants == delivered {
		return "", false
	}
	f := t.top()
	if f.ops[f.pc].op.chooses() {
		return t.gate, true
	}
	return "", false
}

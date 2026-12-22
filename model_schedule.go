package schedtest

import (
	"cmp"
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

// expire processes deadlines, deliveries and callbacks due at the current
// logical time. No actor starts these callbacks, so a failure to start one
// has no site.
func (s *image) expire() {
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
	s.cancelContexts(0, 0)
	for i := range s.timers {
		tm := &s.timers[i]
		if tm.due == 0 || tm.due > s.now {
			continue
		}
		if tm.callback == 0 {
			ch := s.load(tm.handle)
			if s.load(ch+2) == 0 {
				v := Executor{image: s}
				v.Store(ch+2, 1)
				v.Store(ch+3, timeAt(tm.due))
			}
			if tm.period == 0 {
				tm.due = 0
			} else {
				// The next tick is the first after now. late is less than
				// a period, so only the deadline can overflow.
				late := (s.now - tm.due) % tm.period
				tm.due = s.deadline(tm.period - late)
			}
			continue
		}
		tm.due = 0
		if tm.callback == nilFunc {
			panic("go of nil func value")
		}
		slots := s.actors[len(s.actors)-callbackSlots:]
		index := slices.IndexFunc(slots, func(t thread) bool { return len(t.frames) == 0 })
		if index < 0 {
			panic(limitation("too many simultaneous timer callbacks"))
		}
		if s.tracking != nil {
			s.tracking.Unknown = true
		}
		v := Executor{image: s, t: &slots[index]}
		v.t.gate = "timer"
		v.t.variants = 1
		v.invoke(tm.callback)
	}
}

// deadline converts a relative duration to a deadline on the model clock.
// Like Go, it caps a deadline that the clock cannot hold.
func (s *image) deadline(d int64) int64 {
	if d <= 0 {
		return s.now
	}
	if s.now+d < s.now {
		return math.MaxInt64
	}
	return s.now + d
}

// A time.Time word counts nanoseconds, and zero is Go's zero Time. The
// model starts its clock two thousand years later than that, as the native
// runner does, which an int64 cannot span. Words from timeSplit on are
// clock readings, with timeEpoch at clock zero, and words below it lie
// that far from the zero Time. Words order as the times do, and the
// search never sees two words for one time.
const (
	timeSplit = 1 << 58 // nine years
	timeEpoch = 1 << 59
)

// timeAt returns the Time word of a clock reading.
func timeAt(clock int64) int64 {
	return min(clock, math.MaxInt64-timeEpoch) + timeEpoch
}

// addTime models Time.Add. A result past the end of the clock becomes the
// last Time, which stands for never.
func addTime(t, d int64) int64 {
	sum := t + d
	if t >= timeSplit && d > 0 && sum < t {
		return math.MaxInt64
	}
	if t < timeSplit != (sum < timeSplit) || d < 0 && sum > t || d > 0 && sum < t {
		panic(limitation("time.Time.Add leaves the years the model can represent"))
	}
	return sum
}

// subTime models Time.Sub, which caps a difference that a Duration cannot
// hold.
func subTime(t, u int64) int64 {
	switch d := t - u; {
	case t == u:
		return 0
	case u < timeSplit && t >= timeSplit || t > u && (d < 0 || t == math.MaxInt64):
		return math.MaxInt64
	case t < timeSplit && u >= timeSplit || t < u && d > 0:
		return math.MinInt64
	case u == math.MaxInt64:
		return -math.MaxInt64
	default:
		return d
	}
}

// clock implements time package calls against the scenario's logical clock.
func (v *Executor) clock(name string, args []int64) int64 {
	if v.tracking != nil {
		switch name {
		case "time.Now", "time.Since", "time.Until":
			v.tracking.Read |= clockBit
		case "time.AfterFunc", "time.Timer.Reset", "time.Timer.Stop", "time.Ticker.Reset", "time.Ticker.Stop":
			v.tracking.Write |= clockBit
		}
	}
	switch name {
	case "time.Now":
		return timeAt(v.now)
	case "time.Since":
		return subTime(timeAt(v.now), args[0])
	case "time.Until":
		return subTime(args[0], timeAt(v.now))
	case "time.Time.IsZero":
		return boolWord(args[0] == 0)
	case "time.After", "time.Tick", "time.NewTimer", "time.NewTicker":
		return v.channelTimer(name, args[0])
	case "time.AfterFunc":
		if v.check {
			panic("timer in " + v.readOnly())
		}
		return v.newTimer(timer{callback: cmp.Or(args[1], nilFunc), due: v.deadline(args[0])})
	case "time.Timer.Stop", "time.Timer.Reset", "time.Ticker.Stop", "time.Ticker.Reset":
		if v.check {
			panic("timer in " + v.readOnly())
		}
		if name == "time.Ticker.Reset" && args[1] <= 0 {
			panic(libraryPanic("non-positive interval for Ticker.Reset"))
		}
		tm := v.findTimer(args[0])
		if tm == nil {
			kind, method, _ := strings.Cut(strings.TrimPrefix(name, "time."), ".")
			if name == "time.Ticker.Stop" {
				// Go tolerates this one.
				return 0
			}
			panic(libraryPanic("time: " + method + " called on uninitialized " + kind))
		}
		active := tm.due != 0
		// Stop and Reset discard an undelivered value.
		if tm.callback == 0 {
			ch := v.Load(tm.handle)
			if v.Load(ch+2) != 0 {
				active = true
			}
			v.Store(ch+2, 0)
			v.Store(ch+3, 0)
		}
		tm.due = 0
		if name == "time.Ticker.Reset" {
			tm.period = args[1]
		}
		if name == "time.Timer.Reset" || name == "time.Ticker.Reset" {
			tm.due = v.deadline(args[1])
		}
		return boolWord(active)
	}
	panic(limitation("unsupported call " + name))
}

// delay returns the wait until the next relevant clock event, or zero if none
// remains.
func (s *image) delay() time.Duration {
	var d int64
	if s.contextRoot != 0 {
		for a := s.load(s.contextRoot); a != 0; a = s.load(a + ctxNext) {
			due := s.load(a + ctxDeadline)
			if now := timeAt(s.now); due > now && s.load(a+ctxErr) == 0 && (d == 0 || due-now < d) {
				d = due - now
			}
		}
	}
	for _, tm := range s.timers {
		if tm.period > 0 && (s.load(s.load(tm.handle)+2) != 0 || !s.tickerNeeded(s.load(tm.handle))) {
			continue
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
	return t.variants == delivered && (t.gate == "stop" || strings.HasPrefix(t.gate, "Timer.") || strings.HasPrefix(t.gate, "Ticker."))
}

// offer returns the actor's current gate and the number of enabled choices.
func (s *image) offer(id int) (string, int) {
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
		for i := range s.actors {
			if s.actors[i].cond == t.signal {
				n++
			}
		}
		return t.gate, max(1, n)
	}
	return t.gate, t.variants
}

// advance applies one scheduling choice without a reusable workspace.
func (s *image) advance(c Choice) { s.advanceWith(c, nil) }

// advanceWith resumes the selected actor or advances logical time, reusing w
// when available.
func (s *image) advanceWith(c Choice, w *workspace) {
	if c.Actor < 0 {
		s.now += int64(c.Delay)
	} else {
		t := &s.actors[c.Actor]
		var v *Executor
		if w != nil {
			v = &w.executor
		} else {
			v = new(Executor)
		}
		*v = Executor{image: s, t: t, variant: int64(c.Variant), work: w}
		builtin := !t.started && t.gate == spawnBuiltin
		v.resuming, v.resumes = t.started && t.variants != delivered && t.variants != writerArrived, t.gate
		t.wake = 0
		t.started = true
		arrived := t.variants == writerArrived
		t.gate, t.variants, t.mutex, t.signal = "", 0, 0, 0
		if arrived {
			// The writer's guard queues it on this resume.
			t.variants = writerArrived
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
			*t = thread{}
		}
	}
	if s.scratchWords != nil {
		s.resetScratch()
	}
	// The actor failed before anything that is due now could start.
	if s.failure == "" {
		s.expire()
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
		v := Executor{image: s, t: new(thread), check: true}
		v.invoke(fn)
		v.run()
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
		v := Executor{image: s, t: new(thread), check: true}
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
func (p *program) nativeStep(state ModelState, id int) (string, bool) {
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
	switch f.ops[f.pc].call {
	case "schedtest.Actor.Step", "schedtest.Actor.Choose", "schedtest.Actor.ChooseNamed":
		return t.gate, true
	}
	return "", false
}

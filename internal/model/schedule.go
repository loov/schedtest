package model

import (
	"fmt"
	"slices"
	"time"

	"github.com/loov/schedtest/internal/scheduler"
)

// A machine needs a fixed actor count. Reserve slots for outstanding
// callbacks, including callbacks still running when their timer is reset.
const callbackSlots = 4
const clockBit uint64 = 1 << 63

type timer struct{ callback, due, handle, period, ctx word }

func (s *image) expire() {
	s.cancelContexts(0, 0)
	for i := range s.timers {
		tm := &s.timers[i]
		if tm.due == 0 || tm.due > s.now {
			continue
		}
		if tm.callback == 0 {
			ch := s.load(tm.handle)
			if s.load(ch+2) == 0 {
				s.store(ch+2, 1)
				s.store(ch+3, tm.due)
			}
			if tm.period == 0 {
				tm.due = 0
			} else {
				tm.due += ((s.now-tm.due)/tm.period + 1) * tm.period
			}
			continue
		}
		tm.due = 0
		slots := s.actors[len(s.actors)-callbackSlots:]
		index := slices.IndexFunc(slots, func(t thread) bool { return len(t.frames) == 0 })
		if index < 0 {
			s.failure = "model: too many simultaneous timer callbacks"
			return
		}
		if s.tracking != nil {
			s.tracking.Unknown = true
		}
		v := vm{image: s, t: &slots[index]}
		v.t.gate = "timer"
		v.t.variants = 1
		v.invoke(tm.callback)
	}
}

func (s *image) deadline(d word) word {
	if d <= 0 {
		return s.now
	}
	if s.now+d < s.now {
		panic("timer deadline overflow")
	}
	return s.now + d
}

func (v *vm) clock(name string, args []word) word {
	if v.tracking != nil {
		switch name {
		case "time.Now", "time.Since":
			v.tracking.Read |= clockBit
		case "time.AfterFunc", "time.Timer.Reset", "time.Timer.Stop":
			v.tracking.Write |= clockBit
		}
	}
	switch name {
	case "time.Now":
		return v.now
	case "time.Since":
		return v.now - args[0]
	case "time.Time.IsZero":
		return flag(args[0] == 0)
	case "time.After", "time.Tick", "time.NewTimer", "time.NewTicker":
		return v.channelTimer(name, args[0])
	case "time.AfterFunc":
		if v.check {
			panic("timer in invariant")
		}
		if args[1] == 0 {
			panic("nil timer callback")
		}
		return v.newTimer(timer{callback: args[1], due: v.deadline(args[0])})
	case "time.Timer.Stop", "time.Timer.Reset", "time.Ticker.Stop", "time.Ticker.Reset":
		if v.check {
			panic("timer in invariant")
		}
		tm := v.findTimer(args[0])
		active := tm.due != 0
		if tm.callback == 0 {
			ch := v.get(tm.handle)
			if v.get(ch+2) != 0 {
				active = true
			}
			if tm.period == 0 || name == "time.Ticker.Reset" {
				v.put(ch+2, 0)
				v.put(ch+3, 0)
			}
		}
		tm.due = 0
		if name == "time.Ticker.Reset" {
			if args[1] <= 0 {
				panic("non-positive ticker interval")
			}
			tm.period = args[1]
		}
		if name == "time.Timer.Reset" || name == "time.Ticker.Reset" {
			tm.due = v.deadline(args[1])
		}
		return flag(active)
	}
	panic("unsupported call " + name)
}

func (s *image) delay() time.Duration {
	var d word
	if s.contextRoot != 0 {
		for a := s.load(s.contextRoot); a != 0; a = s.load(a + ctxNext) {
			due := s.load(a + ctxDeadline)
			if due > s.now && s.load(a+ctxErr) == 0 && (d == 0 || due-s.now < d) {
				d = due - s.now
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
	return time.Duration(d)
}

func (s *image) offer(id int) (string, int) {
	t := &s.actors[id]
	if len(t.frames) == 0 {
		return "", 0
	}
	if t.wake > s.now {
		return "sleep", 0
	}
	if t.cond != 0 {
		return fmt.Sprintf("Cond.Wait at %d", t.cond), 0
	}
	if t.variants == communication {
		return t.gate, len(s.parked(t).transfers())
	}
	if t.variants == delivered {
		return t.gate, 1
	}
	if t.variants < 0 && t.mutex != 0 {
		return t.gate, int(flag(s.ready(t)))
	}
	if t.mutex != 0 && s.load(t.mutex) != 0 {
		return fmt.Sprintf("Mutex.Lock at %d", t.mutex), 0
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

func (s *image) advance(c scheduler.Choice) { s.advanceWith(c, nil) }
func (s *image) advanceWith(c scheduler.Choice, w *workspace) {
	if c.Actor < 0 {
		s.now += word(c.Delay)
	} else {
		t := &s.actors[c.Actor]
		v := vm{image: s, t: t, variant: word(c.Variant), work: w}
		builtin := !t.started && t.gate == spawnBuiltin
		v.resuming = t.started && t.variants != delivered
		t.wake = 0
		t.started = true
		t.gate, t.variants, t.mutex, t.signal = "", 0, 0, 0
		if builtin {
			v.runBuiltin()
		} else {
			v.run()
		}
		if len(t.frames) == 0 {
			if t.join != 0 {
				v.add(t.join, -1)
			}
			*t = thread{}
		}
	}
	if s.scratchWords != nil {
		s.resetScratch()
	}
	s.expire()
	if s.failure != "" {
		return
	}
	for i, fn := range s.checks {
		v := vm{image: s, t: new(thread), check: true}
		v.invoke(fn)
		v.run()
		if s.failure != "" {
			return
		}
		if v.result == 0 {
			s.violation = true
			s.failure = fmt.Sprintf("invariant %d failed", i+1)
			return
		}
	}
}

// Named func() actors park at registration on both runners. Actors
// taking *Actor only park on explicit Step and Choose in native Go.
func (p *program) nativeStep(state State, id int) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := &p.images[state].actors[id]
	if id >= len(p.entryLabels) {
		return "", false
	}
	if !t.started {
		return p.entryLabels[id], len(t.top().fn.Params) == 0
	}
	if t.variants == delivered {
		return "", false
	}
	f := t.top()
	switch f.ops[f.pc].call {
	case "schedtest.Actor.Step", "schedtest.Actor.Choose":
		return t.gate, true
	}
	return "", false
}

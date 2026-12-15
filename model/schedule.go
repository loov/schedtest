package model

import (
	"fmt"
	"time"

	"github.com/loov/schedtest"
)

// Timer identities are offsets in the timer table. Expiry queues a
// callback. Stopping or resetting cannot retract a queued invocation.
type timer struct{ callback, due, ready word }

func (s *image) initTimers() {
	for range 4 {
		s.actors = append(s.actors, thread{})
	}
}

func (v *vm) clock(name string, args []word) word {
	switch name {
	case "time.Now":
		return v.now
	case "time.Since":
		return v.now - args[0]
	case "time.Time.IsZero":
		return flag(args[0] == 0)
	case "time.AfterFunc":
		if len(v.timers) >= 4 {
			panic("model supports four timers")
		}
		v.timers = append(v.timers, timer{callback: args[1], due: v.now + max(0, args[0])})
		return word(len(v.timers))
	case "time.Timer.Stop", "time.Timer.Reset":
		tm := &v.timers[args[0]-1]
		active := tm.due != 0
		tm.due = 0
		if name == "time.Timer.Reset" {
			tm.due = v.now + max(0, args[1])
		}
		return flag(active)
	}
	panic("unsupported call " + name)
}
func (s *image) delay() time.Duration {
	var d word
	for _, tm := range s.timers {
		if tm.due != 0 && (d == 0 || tm.due-s.now < d) {
			d = tm.due - s.now
		}
	}
	return time.Duration(d)
}
func (s *image) offer(id int) (string, int) {
	t := &s.actors[id]
	if len(t.frames) == 0 {
		i := id - (len(s.actors) - 4)
		if i >= 0 && i < len(s.timers) && s.timers[i].ready != 0 {
			return "timer", 1
		}
		return "", 0
	}
	if t.cond != 0 || t.mutex != 0 && s.memory[t.mutex/16].data[t.mutex%16] != 0 {
		return "", 0
	}
	return t.gate, t.variants
}

func (s *image) advance(c schedtest.Choice) {
	if c.Actor < 0 {
		s.now += word(c.Delay)
	} else {
		t := &s.actors[c.Actor]
		v := vm{image: s, t: t, variant: word(c.Variant)}
		if len(t.frames) == 0 {
			tm := &s.timers[c.Actor-(len(s.actors)-4)]
			tm.ready--
			v.invoke(tm.callback)
		} else {
			v.resuming = t.started
		}
		t.started = true
		t.gate, t.variants, t.mutex = "", 0, 0
		v.run()
		if len(t.frames) == 0 {
			*t = thread{}
		}
	}
	for i := range s.timers {
		tm := &s.timers[i]
		if tm.due != 0 && tm.due <= s.now {
			tm.ready++
			tm.due = 0
		}
	}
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
			s.failure = fmt.Sprintf("invariant %d failed", i+1)
			return
		}
	}
}

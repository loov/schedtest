package schedtest

import (
	"cmp"
	"go/types"
)

// newTimer registers tm under a fresh one-word handle and returns the handle.
func (v *Executor) newTimer(tm timer) int64 {
	if v.check {
		panic("timer in " + v.readOnly())
	}
	tm.handle = v.allocate(1, opaque)
	v.timers = append(v.timers, tm)
	return tm.handle
}

// channelTimer schedules a timer or ticker and returns the handle or channel
// requested by the caller. The handle stores C, a channel with room for one
// delivery, so Stop and Reset can withdraw an unreceived value.
func (v *Executor) channelTimer(name string, d int64) int64 {
	tm := timer{due: v.deadline(d)}
	if name == "time.NewTicker" || name == "time.Tick" {
		if d <= 0 {
			if name == "time.Tick" {
				return 0
			}
			panic(libraryPanic("non-positive interval for NewTicker"))
		}
		tm.period = d
	}
	h := v.newTimer(tm)
	ch := v.channel(1, types.Typ[types.Int64])
	v.Store(h, ch)
	if name == "time.After" || name == "time.Tick" {
		return ch
	}
	return h
}

// findTimer locates the timer associated with a Go timer handle, or nil
// for a zero Timer or Ticker.
func (v *Executor) findTimer(handle int64) *timer {
	if handle == 0 {
		panic(nilDereference)
	}
	for i := range v.timers {
		if v.timers[i].handle == handle {
			return &v.timers[i]
		}
	}
	return nil
}

// timerChannel reports whether a timer owns the channel's pending delivery.
func (v *Executor) timerChannel(ch int64) bool {
	for _, tm := range v.timers {
		if tm.handle != 0 && tm.callback == 0 && v.load(tm.handle) == ch {
			return true
		}
	}
	return false
}

// tickerNeeded reports whether a receiver can use another tick. An unattended
// ticker must let the clock stop.
func (s *image) tickerNeeded(ch int64) bool {
	for i := range s.actors {
		t := &s.actors[i]
		if t.variants != communication {
			continue
		}
		var buf [4]endpoint
		cases, _ := s.parked(t).endpoints(buf[:0])
		for _, c := range cases {
			if !c.send && c.addr == ch {
				return true
			}
		}
	}
	return false
}

const stopCallback int64 = -1

// afterContext registers a cancellation callback and returns a function that
// can stop it. The stop function holds the timer's index, so a callback's
// entry stays in the timer list after it runs or stops, and collection keeps
// every timer while contexts exist. A scenario that registers callbacks in a
// loop grows every later state. Stop functions that hold a handle instead
// would let collection drop them.
func (v *Executor) afterContext(ctx, fn int64) int64 {
	if v.check {
		panic("context.AfterFunc in " + v.readOnly())
	}
	if ctx == 0 {
		panic(nilDereference)
	}
	ctx = v.cancelSource(ctx)
	v.timers = append(v.timers, timer{ctx: ctx, callback: cmp.Or(fn, nilFunc)})
	stop := v.pack(stopCallback, int64(len(v.timers)-1))
	if ctx > 0 && v.Load(ctx+ctxErr) != 0 {
		v.startCallbacks(ctx)
	}
	return stop
}

// nilFunc is the callback of a timer or context.AfterFunc registered with a
// nil function. Go fails only when it starts the callback, which is fatal.
const nilFunc int64 = -1

// stopFunc recognizes the closure returned by context.AfterFunc.
func (v *Executor) stopFunc(fn int64) bool {
	return fn > 0 && int(fn) < len(v.values) && len(v.values[fn]) == 2 && v.values[fn][0] == stopCallback
}

// stopContext removes a cancellation callback and reports whether it was still
// pending.
func (v *Executor) stopContext(fn int64) int64 {
	if v.check {
		panic("context.AfterFunc stop in " + v.readOnly())
	}
	v.act()
	tm := &v.timers[v.values[fn][1]]
	pending := tm.callback != 0
	*tm = timer{}
	return boolWord(pending)
}

// startCallbacks spawns each pending callback for ctx once.
func (s *image) startCallbacks(ctx int64) {
	for i, tm := range s.timers {
		if tm.ctx != ctx || tm.handle != 0 || tm.callback == 0 {
			continue
		}
		s.timers[i] = timer{}
		if tm.callback == nilFunc {
			s.failure = "go of nil func value"
			return
		}
		v := Executor{image: s}
		v.spawn(tm.callback, nil, 0)
	}
}

package schedtest

import "go/types"

// newTimer stores C in the timer handle and keeps one pending delivery private
// so Stop and Reset can withdraw it before a receive.
func (v *Executor) newTimer(tm timer) int64 {
	if v.check {
		panic("timer in invariant")
	}
	tm.handle = v.allocate(1, opaque)
	v.timers = append(v.timers, tm)
	return tm.handle
}

// channelTimer schedules a timer or ticker and returns the handle or channel
// requested by the caller.
func (v *Executor) channelTimer(name string, d int64) int64 {
	tm := timer{due: v.deadline(d)}
	if name == "time.NewTicker" || name == "time.Tick" {
		if d <= 0 {
			if name == "time.Tick" {
				return 0
			}
			panic("non-positive ticker interval")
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

// findTimer locates the timer associated with a Go timer handle.
func (v *Executor) findTimer(handle int64) *timer {
	for i := range v.timers {
		if handle != 0 && v.timers[i].handle == handle {
			return &v.timers[i]
		}
	}
	panic("uninitialized timer")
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
		cases, _ := s.parked(t).endpoints()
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
// can stop it.
func (v *Executor) afterContext(ctx, fn int64) int64 {
	if ctx == 0 || fn == 0 || v.check {
		panic("invalid context.AfterFunc")
	}
	ctx = v.cancelSource(ctx)
	v.timers = append(v.timers, timer{ctx: ctx, callback: fn})
	stop := v.pack(stopCallback, int64(len(v.timers)-1))
	if ctx > 0 && v.Load(ctx+ctxErr) != 0 {
		v.startCallbacks(ctx)
	}
	return stop
}

// stopFunc recognizes the closure returned by context.AfterFunc.
func (v *Executor) stopFunc(fn int64) bool {
	return fn > 0 && int(fn) < len(v.values) && len(v.values[fn]) == 2 && v.values[fn][0] == stopCallback
}

// stopContext removes a cancellation callback and reports whether it was still
// pending.
func (v *Executor) stopContext(fn int64) int64 {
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
		v := Executor{image: s}
		v.spawn(tm.callback, nil, 0)
	}
}

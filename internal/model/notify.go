package model

import "go/types"

// A timer handle is a heap cell containing C. Keep a single pending
// delivery private so Stop and Reset can withdraw it before a receive.
func (v *vm) newTimer(tm timer) word {
	if v.check {
		panic("timer in invariant")
	}
	tm.handle = v.allocate(1, opaque)
	v.timers = append(v.timers, tm)
	return tm.handle
}

func (v *vm) channelTimer(name string, d word) word {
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
	v.put(h, ch)
	if name == "time.After" || name == "time.Tick" {
		return ch
	}
	return h
}

func (v *vm) findTimer(handle word) *timer {
	for i := range v.timers {
		if handle != 0 && v.timers[i].handle == handle {
			return &v.timers[i]
		}
	}
	panic("uninitialized timer")
}

func (v *vm) timerChannel(ch word) bool {
	for _, tm := range v.timers {
		if tm.handle != 0 && tm.callback == 0 && v.load(tm.handle) == ch {
			return true
		}
	}
	return false
}

// A ticker with no receiver must not advance the clock forever.
func (s *image) tickerNeeded(ch word) bool {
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

const stopCallback word = -1

func (v *vm) afterContext(ctx, fn word) word {
	if ctx == 0 || fn == 0 || v.check {
		panic("invalid context.AfterFunc")
	}
	ctx = v.cancelSource(ctx)
	v.timers = append(v.timers, timer{ctx: ctx, callback: fn})
	stop := v.pack(stopCallback, word(len(v.timers)-1))
	if ctx > 0 && v.get(ctx+ctxErr) != 0 {
		v.startCallbacks(ctx)
	}
	return stop
}

func (v *vm) stopFunc(fn word) bool {
	return fn > 0 && int(fn) < len(v.values) && len(v.values[fn]) == 2 && v.values[fn][0] == stopCallback
}

func (v *vm) stopContext(fn word) word {
	tm := &v.timers[v.values[fn][1]]
	pending := tm.callback != 0
	*tm = timer{}
	return flag(pending)
}

func (s *image) startCallbacks(ctx word) {
	for i, tm := range s.timers {
		if tm.ctx != ctx || tm.handle != 0 || tm.callback == 0 {
			continue
		}
		s.timers[i] = timer{}
		v := vm{image: s}
		v.spawn(tm.callback, nil, 0)
	}
}

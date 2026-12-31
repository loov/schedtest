package schedtest

import (
	"cmp"
	"go/types"
	"reflect"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// A Timer or Ticker has C and an initialization field. Go 1.28 replaced
// the boolean with a pointer to the original object. A whole-value write
// replaces both words but cannot change the runtime delivery channel.
const (
	timerInit     = 1
	timerDelivery = 2
)

var timerSelf = reflect.TypeFor[time.Timer]().Field(timerInit).Type.Kind() == reflect.Pointer

// newTimer registers tm under a fresh handle and returns the handle.
func (v *executor) newTimer(tm timer) int64 {
	if v.mode == inInvariant || v.mode == inContract {
		panic(search.Misuse("timer in " + v.mode.String()))
	}
	if tm.callback != 0 && tm.due == 0 {
		// context.AfterFunc exposes only a stop function.
		tm.handle = v.allocate(1, opaque)
	} else {
		tm.handle = v.backingStore(timerDelivery+boolWord(tm.callback == 0), timerStorage, nil)
		init := int64(1)
		if timerSelf {
			init = tm.handle
		}
		v.Store(tm.handle+timerInit, init)
	}
	v.timers = append(v.timers, tm)
	return tm.handle
}

// channelTimer schedules a timer or ticker and returns the handle or channel
// requested by the caller. The handle stores C, a channel with room for one
// delivery, so Stop and Reset can withdraw an unreceived value.
func (v *executor) channelTimer(name string, d int64) int64 {
	var tm timer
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
	// Assigning to C cannot redirect delivery, Stop or Reset.
	v.Store(h+timerDelivery, ch)
	v.arm(&v.timers[len(v.timers)-1], d)
	if name == "time.After" || name == "time.Tick" {
		return ch
	}
	return h
}

// findTimer locates the timer associated with a Go timer handle, or nil
// for a zero Timer or Ticker.
func (v *executor) findTimer(handle int64) *timer {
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
func (v *executor) timerChannel(ch int64) bool {
	for _, tm := range v.timers {
		if tm.handle != 0 && tm.callback == 0 && v.load(tm.handle+timerDelivery) == ch {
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
// can stop it. A handle keeps the stop function valid when the collector
// moves or discards other timers.
func (v *executor) afterContext(ctx, fn int64) int64 {
	if ctx == 0 {
		panic(nilDereference)
	}
	ctx = v.cancelSource(ctx)
	if ctx > 0 {
		v.finishCancellation(ctx)
		v.contextDone(ctx)
	}
	handle := v.newTimer(timer{ctx: ctx, callback: cmp.Or(fn, nilFunc)})
	stop := v.pack(stopCallback, handle)
	if ctx > 0 && v.Load(ctx+ctxErr) != 0 {
		v.startCallbacks(ctx)
	}
	return stop
}

// nilFunc is the callback of a timer or context.AfterFunc registered with a
// nil function. Go fails only when it starts the callback, which is fatal.
const nilFunc int64 = -1

// stopFunc recognizes the closure returned by context.AfterFunc.
func (v *executor) stopFunc(fn int64) bool {
	return fn > 0 && int(fn) < len(v.values) && len(v.values[fn]) == 2 && v.values[fn][0] == stopCallback
}

// stopContext removes a cancellation callback and reports whether it was still
// pending.
func (v *executor) stopContext(fn int64) int64 {
	v.act()
	tm := v.findTimer(v.values[fn][1])
	if tm == nil {
		return 0
	}
	// Stop claims the callback before removing it under the parent's
	// mutex. A concurrent cancellation must finish before removal returns.
	ctx := tm.ctx
	*tm = timer{}
	if ctx > 0 {
		v.finishCancellation(ctx)
	}
	return 1
}

// startCallbacks spawns each pending callback for ctx once.
func (v *executor) startCallbacks(ctx int64) bool {
	started := false
	for i, tm := range v.timers {
		if tm.ctx != ctx || tm.callback == 0 {
			continue
		}
		v.timers[i] = timer{}
		v.spawn(max(tm.callback, 0), nil, 0) // nilFunc fails like go with nil
		started = true
	}
	return started
}

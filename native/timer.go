package native

import (
	"sync/atomic"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// Timer is a controlled one-shot timer. Its deadline and the start
// of its callback are separate scheduling events.
type Timer struct {
	deadline time.Time
	stopped  atomic.Bool
}

// AfterFunc registers a timer during setup. The scheduler offers the
// nearest deadline as a clock advance, alongside other choices. Once
// due, the callback is a ready actor and can use controlled locks.
func (r *Scheduler) AfterFunc(name string, d time.Duration, fn func(*Actor)) *Timer {
	r.requireSetup("AfterFunc")
	if fn == nil {
		panic(search.Misuse("schedtest: nil actor"))
	}
	site := callerSite(1)
	t := &Timer{deadline: time.Now().Add(d)}
	actor := r.Go(func(a *Actor) {
		if a.park(offer{label: "fire " + name, variants: 1, timer: t, site: site}) >= 0 {
			a.stepped = false
			fn(a)
		}
	})
	if r.scenario {
		actor.name = name
	}
	return t
}

// Stop cancels a timer before its deadline. It returns false for a
// stopped timer or a due callback, even if it has yet to run.
// Call from setup or a scheduled actor.
func (t *Timer) Stop() bool {
	// Several actors can run deferred stops together during teardown.
	return t.remaining() != 0 && t.stopped.CompareAndSwap(false, true)
}

// remaining returns the time until the deadline, clamped to zero once due.
func (t *Timer) remaining() time.Duration {
	return max(time.Until(t.deadline), 0)
}

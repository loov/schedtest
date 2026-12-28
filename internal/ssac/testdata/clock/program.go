package clock

import (
	"time"

	st "github.com/loov/schedtest"
)

func pause() { time.Sleep(2 * time.Nanosecond) }

func Sleepers(s *st.Scenario) {
	var n int
	s.Go("long", func(a *st.Actor) {
		old := n
		pause()
		n = old + 1
	})
	s.Go("short", func(a *st.Actor) {
		time.Sleep(0)
		time.Sleep(-1)
		time.Sleep(1)
		n++
		time.Sleep(1)
		n++
	})
	s.Invariant(func() bool { return n <= 3 })
}

func Saturate(s *st.Scenario) {
	s.Go("late", func(a *st.Actor) {
		time.Sleep(1)
		time.Sleep(1<<63 - 1)
		time.Sleep(10)
	})
}

func DelayedWrite(s *st.Scenario) {
	var n int
	s.Go("write", func(*st.Actor) {
		pause()
		n++
		panic("after wake")
	})
}

func later(d time.Duration) { time.Sleep(d) }

func Variable(s *st.Scenario) {
	var n int
	s.Go("variable", func(a *st.Actor) {
		d := time.Duration(a.Choose("d", 4) - 1)
		a.Step("saved")
		later(d)
		n++
	})
	s.Go("peer", func(a *st.Actor) {
		time.Sleep(time.Duration(n + 1))
		n++
	})
	s.Invariant(func() bool { return n <= 2 })
}

func future(d time.Duration) time.Time { return time.Now().Add(d) }

func Elapsed(s *st.Scenario) {
	var n int
	s.Go("watch", func(a *st.Actor) {
		start := time.Now()
		next := future(2)
		time.Sleep(1)
		now := time.Now()
		if now.Before(start) || !now.After(start) || now.Equal(start) || now.IsZero() || time.Since(start) != now.Sub(start) || time.Until(next) != next.Sub(now) {
			panic("bad elapsed time")
		}
		if next.Compare(now) <= 0 {
			n++
		}
	})
	s.Go("other", func(*st.Actor) { time.Sleep(3) })
	s.Invariant(func() bool { return n <= 1 })
}

func Extremes(s *st.Scenario) {
	s.Go("watch", func(a *st.Actor) {
		var zero time.Time
		if !zero.IsZero() || time.Since(zero) != 1<<63-1 || time.Until(zero) != -1<<63 {
			panic("zero")
		}
		early := zero.Add(-time.Hour)
		now := time.Now()
		late := now.Add(1<<63 - 1)
		a.Step("saved")
		if !early.Before(zero) || zero.Sub(early).Milliseconds() != 3600000 || late.Sub(now) != 1<<63-1 || now.Sub(late) != -(1<<63-1) || late.Sub(early) != 1<<63-1 {
			panic("large interval")
		}
	})
}
func OutOfRange(s *st.Scenario) {
	s.Go("past", func(*st.Actor) { time.Now().Add(-1 << 63) })
}

// A saved time must retain the value read before the peer publishes
// a later instant, even if the reader resumes after that publication.
func Stamp(s *st.Scenario) {
	start := time.Now()
	stamp := time.Now()
	s.Go("watch", func(a *st.Actor) {
		old := stamp
		a.Step("hold")
		if old.Before(start) || old.After(stamp) || time.Since(old) < 0 {
			panic("bad stamp")
		}
	})
	s.Go("clock", func(*st.Actor) { time.Sleep(2); stamp = time.Now() })
}

func waitFor(d time.Duration) time.Time { return <-time.After(d) }

func After(s *st.Scenario) {
	var n int
	s.Go("wait", func(a *st.Actor) {
		d := time.Duration(a.Choose("d", 4) - 1)
		start := time.Now()
		at := waitFor(d)
		if d < 0 {
			d = 0
		}
		if at.Sub(start) != d || at.After(time.Now()) {
			panic("wrong delivery")
		}
		n++
	})
	s.Go("later", func(*st.Actor) { <-time.After(3); n++ })
	s.Invariant(func() bool { return n <= 2 })
}

func delayedReceive(d time.Duration) {
	c := time.After(d)
	time.Sleep(1)
	<-c
}

func DelayedReceive(s *st.Scenario) {
	s.Go("wait", func(*st.Actor) { delayedReceive(2) })
}

func ReusedChannel(s *st.Scenario) {
	s.Go("wait", func(*st.Actor) {
		c := time.After(0)
		<-c
		<-c
	})
}

func RepeatedAfter(s *st.Scenario) {
	s.Go("wait", func(*st.Actor) {
		before := time.Now()
		for i := 0; i < 2; i++ {
			if waitFor(1).Sub(before) != time.Duration(i+1) {
				panic("stale delivery")
			}
		}
		c := time.After(-1)
		if !(<-c).Equal(time.Now()) {
			panic("early")
		}
	})
}

func Pending(s *st.Scenario) {
	var n int
	s.Go("wait", func(a *st.Actor) {
		start := time.Now()
		first, second := time.After(1), time.After(2)
		a.Step("armed")
		if cap(first) != 0 || len(second) != 0 {
			panic("timer queue exposed")
		}
		late := <-second
		early := <-first
		if early.Sub(start) != 1 || late.Sub(start) != 2 {
			panic("swapped")
		}
		n++
	})
	s.Go("peer", func(*st.Actor) { time.Sleep(3); n++ })
	s.Invariant(func() bool { return n <= 2 })
}

func Dropped(s *st.Scenario) {
	s.Group("timer", 2, func(a *st.Actor) {
		time.After(time.Duration(a.Index() + 1))
		a.Step("dropped")
	})
}

func Escapes(s *st.Scenario) {
	var dest <-chan time.Time
	s.Go("escape", func(*st.Actor) { dest = time.After(1) })
	s.Go("peer", func(*st.Actor) { <-dest })
}

func DroppedLoop(s *st.Scenario) {
	s.Go("wait", func(*st.Actor) {
		for range 2 {
			time.After(1)
		}
	})
}
func Controlled(s *st.Scenario) {
	var n int
	s.Go("watch", func(a *st.Actor) {
		tm := time.NewTimer(1)
		if !tm.Stop() || tm.Stop() {
			panic("stop")
		}
		if tm.Reset(1) {
			panic("stopped timer")
		}
		start := time.Now()
		if !tm.Reset(2) {
			panic("reset")
		}
		got := <-tm.C
		if got.Sub(start) != 2 || tm.Stop() {
			panic("stale timer")
		}
		n++
	})
	s.Go("peer", func(*st.Actor) { time.Sleep(3); n++ })
	s.Invariant(func() bool { return n <= 2 })
}

func QuietReset(s *st.Scenario) {
	s.Go("watch", func(a *st.Actor) {
		tm := time.NewTimer(1)
		ch := tm.C
		a.Step("armed")
		if !tm.Stop() {
			panic("stale")
		}
		d := time.Duration(a.Choose("d", 3) - 1)
		if tm.Reset(d) {
			panic("stopped")
		}
		start := time.Now()
		got := <-ch
		if d < 0 {
			d = 0
		}
		if got.Sub(start) != d {
			panic("delivery")
		}
	})
}

func Rebound(s *st.Scenario) {
	s.Go("watch", func(*st.Actor) {
		tm := time.NewTimer(1)
		tm.C = time.After(2)
		<-tm.C
	})
}

func Overlap(s *st.Scenario) {
	s.Go("watch", func(*st.Actor) {
		for range 2 {
			time.NewTimer(1)
		}
	})
}

func ReadThenReset(s *st.Scenario) {
	d := 1
	s.Go("watch", func(a *st.Actor) {
		tm := time.NewTimer(1)
		a.Step("armed")
		if !tm.Reset(time.Duration(d)) {
			panic("stale")
		}
		<-tm.C
	})
	s.Go("peer", func(*st.Actor) { d = 2 })
}

func Ticking(s *st.Scenario) {
	var n int
	s.Go("watch", func(a *st.Actor) {
		start := time.Now()
		tick := time.NewTicker(2)
		time.Sleep(5)
		got := <-tick.C
		if got.Sub(start) != 2 {
			panic("first")
		}
		second := <-tick.C
		if second.Sub(start) < 6 || second.Sub(start)%2 != 0 {
			panic("phase")
		}
		tick.Reset(1)
		now := time.Now()
		if (<-tick.C).Sub(now) != 1 {
			panic("stale")
		}
		tick.Stop()
		n++
	})
	s.Go("peer", func(*st.Actor) { time.Sleep(7); n++ })
	s.Invariant(func() bool { return n <= 2 })
}
func Longest(s *st.Scenario) {
	s.Go("watch", func(a *st.Actor) {
		tm := time.NewTimer(1<<63 - 1)
		if !tm.Stop() {
			panic("fired")
		}
		tick := time.NewTicker(1<<63 - 1)
		tick.Stop()
	})
}

func InvalidTicker(s *st.Scenario) {
	s.Go("watch", func(*st.Actor) { time.NewTicker(0) })
}

func InvalidReset(s *st.Scenario) {
	s.Go("watch", func(*st.Actor) {
		t := time.NewTicker(2)
		t.Reset(-1)
	})
}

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

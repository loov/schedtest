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

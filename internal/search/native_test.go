package search_test

import (
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
)

func TestRandomNative(t *testing.T) {
	search.CheckRandomNative(t, func(m search.Machine[search.RandomState], lengths [3]int, check func(search.RandomState) error, o search.Options) (search.Stats, error) {
		return native.ExploreScheduler(t, func(r *native.Scheduler) {
			var s search.RandomState
			for i := range lengths {
				r.Go(func(a *native.Actor) {
					for int(s.PC[i]) < lengths[i] {
						v := a.Await("step", func() int { _, n := m.Offer(s, i); return n })
						if v < 0 {
							return
						}
						s = m.Resume(s, search.Choice{Actor: i, Variant: v})
					}
				})
			}
			if m.Delay != nil {
				r.Delay = func() time.Duration { return m.Delay(s) }
				r.Before = func(c search.Choice) {
					if c.Actor < 0 {
						s = m.Resume(s, c)
					}
				}
			}
			r.State = func(st *native.State) { st.Add("state", s) }
			r.Check = func() error { return check(s) }
			r.Blocked = func() error { return nil }
		}, o)
	})
}

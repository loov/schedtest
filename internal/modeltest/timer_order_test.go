package modeltest

import (
	"context"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// startTwice calls start in two actors, the second with twice the delay when
// apart is set. kept outlives the actors.
func startTwice(s *schedtest.Scenario, apart bool, start func(a *schedtest.Actor, d time.Duration, kept *[2]<-chan time.Time)) {
	var kept [2]<-chan time.Time
	s.Group("timer", 2, func(a *schedtest.Actor) {
		d := time.Second
		if apart && a.Index() == 1 {
			d *= 2
		}
		start(a, d, &kept)
	})
}

// startTimers lists each way to start a timer, with its channel or handle
// kept by the actor, by another callback or by nothing.
var startTimers = map[string]func(s *schedtest.Scenario, apart bool){
	"After": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) { <-time.After(d) })
	},
	"After expired": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(*schedtest.Actor, time.Duration, *[2]<-chan time.Time) { <-time.After(0) })
	},
	"After dropped": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(a *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			time.After(d)
			a.Step("dropped")
		})
	},
	"After stored": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(a *schedtest.Actor, d time.Duration, kept *[2]<-chan time.Time) {
			kept[a.Index()] = time.After(d)
			a.Step("stored")
			<-kept[a.Index()]
		})
	},
	"After twice": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			x, y := time.After(2*d), time.After(d)
			<-y
			<-x
		})
	},
	"After in callback": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(a *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			c := time.After(d)
			if a.Index() == 0 {
				a.Step("callback")
				time.AfterFunc(2*d, func() { <-c })
			}
		})
	},
	"NewTimer": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) { <-time.NewTimer(d).C })
	},
	"NewTimer stopped": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(a *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			tm := time.NewTimer(d)
			a.Step("started")
			if !tm.Stop() {
				<-tm.C
			}
		})
	},
	"NewTimer reset": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(a *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			tm := time.NewTimer(d)
			a.Step("started")
			tm.Reset(d)
			<-tm.C
		})
	},
	"NewTicker": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			tick := time.NewTicker(d)
			<-tick.C
			tick.Stop()
		})
	},
	"Tick": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) { <-time.Tick(d) })
	},
	"AfterFunc": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			done := make(chan bool)
			time.AfterFunc(d, func() { close(done) })
			<-done
		})
	},
	"WithTimeout": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			ctx, cancel := context.WithTimeout(context.Background(), d)
			<-ctx.Done()
			cancel()
		})
	},
	"WithDeadline": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(d))
			<-ctx.Done()
			cancel()
		})
	},
	"After with context": func(s *schedtest.Scenario, apart bool) {
		startTwice(s, apart, func(_ *schedtest.Actor, d time.Duration, _ *[2]<-chan time.Time) {
			ctx, cancel := context.WithTimeout(context.Background(), d)
			defer cancel()
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		})
	},
}

// timerLanes starts a timer in each lane of a slice.
func timerLanes(s *schedtest.Scenario, _ bool) {
	type worker int
	kept := make([]<-chan time.Time, 2)
	for id := range worker(2) {
		s.Go("timer", func(a *schedtest.Actor) {
			kept[id] = time.After(time.Second)
			a.Step("stored")
			<-kept[id]
		})
	}
	schedtest.Lanes(s, 0, kept)
}

// TestTimerOrder checks that every reduction agrees with the full search on
// actors that start timers in either order.
func TestTimerOrder(t *testing.T) {
	verify := func(name string, apart bool, setup func(*schedtest.Scenario, bool), options ...schedtest.Options) {
		m, err := schedtest.CompileCase(apart, setup)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, o := range options {
			o.Verify = true
			if _, err := m.Explore(o); err != nil {
				t.Errorf("%s, apart=%v, reduction=%d, symmetry=%v: %v", name, apart, o.Reduction, o.Symmetry, err)
			}
		}
	}
	for name, setup := range startTimers {
		for _, apart := range []bool{false, true} {
			verify(name, apart, setup,
				schedtest.Options{},
				schedtest.Options{Reduction: schedtest.ReductionPartialOrder},
				schedtest.Options{Reduction: schedtest.ReductionDynamicOrder},
				schedtest.Options{Reduction: schedtest.ReductionDPOR})
		}
	}
	verify("lanes", false, timerLanes, schedtest.Options{}, schedtest.Options{Symmetry: true})
}

// A callback due now may still be pending when Stop or Reset runs.
func TestImmediateTimerDispatch(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"zero": func(s *schedtest.Scenario) {
			s.Go("timer", func(a *schedtest.Actor) { recordStop(a, time.AfterFunc(0, func() {}).Stop()) })
		},
		"negative": func(s *schedtest.Scenario) {
			s.Go("timer", func(a *schedtest.Actor) { recordStop(a, time.AfterFunc(-1, func() {}).Stop()) })
		},
		"reset to zero": func(s *schedtest.Scenario) {
			s.Go("timer", func(a *schedtest.Actor) {
				tm := time.AfterFunc(time.Hour, func() {})
				tm.Reset(0)
				recordStop(a, tm.Stop())
			})
		},
		"reset from zero": func(s *schedtest.Scenario) {
			s.Go("timer", func(a *schedtest.Actor) {
				tm := time.AfterFunc(0, func() {})
				active := tm.Reset(time.Hour)
				tm.Stop()
				recordStop(a, active)
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := outcomes(t, setup, true)
			if !got["pending "] || !got["fired "] {
				t.Errorf("got %v", got)
			}
			schedtest.Check(t, setup, schedtest.Options{Verify: true})
		})
	}
}

func recordStop(a *schedtest.Actor, active bool) {
	if active {
		a.Step("out/pending")
	} else {
		a.Step("out/fired")
	}
}

// Dispatching one timer must leave the other pending. Only the callbacks
// that beat Stop can run, even after the timer handles stop being live.
func TestDispatchOneTimer(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var ran [2]bool
		s.Go("stop", func(a *schedtest.Actor) {
			x := time.AfterFunc(0, func() { ran[0] = true })
			y := time.AfterFunc(0, func() { ran[1] = true })
			left, right := x.Stop(), y.Stop()
			if left == right {
				a.Step("out/same")
			} else if left {
				a.Step("out/left")
			} else {
				a.Step("out/right")
			}
			if left && ran[0] || right && ran[1] {
				panic("stopped callback ran")
			}
		})
	}
	got := outcomes(t, setup, true)
	if !got["left "] || !got["right "] || !got["same "] {
		t.Errorf("got %v", got)
	}
	schedtest.Check(t, setup, schedtest.Options{Verify: true})
}

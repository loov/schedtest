package modeltest

import (
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// A stopped callback can form a cycle with its timer even after the
// last external reference disappears.
func TestDiscardStoppedTimer(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("timer", func(a *schedtest.Actor) {
			if a.Choose("create", 2) != 0 {
				var tm *time.Timer
				tm = time.AfterFunc(time.Hour, func() { tm.Reset(time.Hour) })
				if !tm.Stop() {
					panic("already stopped")
				}
			}
			a.Step("done")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Resume(m.Initial, schedtest.Choice{Actor: 0})
	x := m.Resume(s, schedtest.Choice{Actor: 0})
	y := m.Resume(s, schedtest.Choice{Actor: 0, Variant: 1})
	if gate, _ := m.Offer(y, 0); gate != "Timer.Stop" {
		t.Fatalf("stopped at %q", gate)
	}
	y = m.Resume(y, schedtest.Choice{Actor: 0})
	if x != y {
		t.Fatal("stopped timer retained its callback", m.Check(y))
	}
	m.Search(t, schedtest.Options{Verify: true})
}

func TestDiscardExpiredTimer(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("timer", func(a *schedtest.Actor) {
			if a.Choose("create", 2) != 0 {
				time.AfterFunc(0, func() {})
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Resume(m.Initial, schedtest.Choice{Actor: 0})
	x := m.Resume(s, schedtest.Choice{Actor: 0})
	y := m.Resume(s, schedtest.Choice{Actor: 0, Variant: 1})
	if _, n := m.Offer(y, 1); n != 1 {
		t.Fatal("lost runnable callback")
	}
	if got := m.Resume(y, schedtest.Choice{Actor: 1}); got != x {
		t.Fatal("expired timer survived callback", m.Check(got))
	}
}

func TestTimerReachability(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go("retain", func(a *schedtest.Actor) {
				// Only the second callback holds the first timer.
				first := time.AfterFunc(time.Hour, func() {})
				first.Stop()
				second := time.AfterFunc(time.Hour, func() {
					if first.Reset(time.Hour) || !first.Stop() {
						panic("lost first timer")
					}
				})
				second.Stop()
				a.Step("reset")
				if second.Reset(time.Second) {
					panic("still active")
				}
			})
		}, schedtest.Options{})
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go("channel", func(a *schedtest.Actor) {
				ch := time.After(0)
				a.Step("expired")
				if cap(ch) != 0 || len(ch) != 0 {
					panic("lost timer channel")
				}
				<-ch
			})
		}, schedtest.Options{})
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go("callback", func(a *schedtest.Actor) {
				var tm *time.Timer
				tm = time.AfterFunc(0, func() {
					if tm.Reset(time.Hour) || !tm.Stop() {
						panic("lost fired timer")
					}
				})
			})
		}, schedtest.Options{})
	}
}

// An unattended ticker cannot advance the clock. Once neither its
// handle nor its delivery channel is reachable, it can disappear.
func TestDiscardTicker(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("timer", func(a *schedtest.Actor) {
			switch a.Choose("create", 3) {
			case 1:
				time.Tick(time.Second)
			case 2:
				for range 3 {
					time.NewTicker(time.Second)
				}
			}
			a.Step("done")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Resume(m.Initial, schedtest.Choice{})
	skipped := m.Resume(s, schedtest.Choice{})
	for _, variant := range []int{1, 2} {
		got := m.Resume(s, schedtest.Choice{Variant: variant})
		if got != skipped {
			t.Errorf("variant %d retained discarded ticker: %v", variant, m.Check(got))
		}
	}
	m.Search(t, schedtest.Options{Verify: true})
}

func TestRetainTicker(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("timer", func(a *schedtest.Actor) {
			ch := time.Tick(time.Second)
			ticker := time.NewTicker(time.Hour)
			a.Step("wait")
			<-ch
			ticker.Reset(time.Second)
			<-ticker.C
			ticker.Stop()
		})
	}
	schedtest.Check(t, setup, schedtest.Options{Verify: true})
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, setup, schedtest.Options{})
}

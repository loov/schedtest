package modeltest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestCollectTimersWithContext(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		ctx := context.Background()
		s.Go("timer", func(a *schedtest.Actor) {
			if a.Choose("create", 2) != 0 {
				if !time.NewTimer(time.Hour).Stop() {
					panic("timer already stopped")
				}
				if !context.AfterFunc(ctx, func() { panic("stopped") })() {
					panic("callback already stopped")
				}
			}
			a.Step("done")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	step := schedtest.Choice{Actor: 0}
	start := m.Resume(m.Initial, step)
	x := m.Resume(start, step)
	y := m.Resume(start, schedtest.Choice{Actor: 0, Variant: 1})
	for range 4 {
		if gate, _ := m.Offer(y, 0); gate == "done" {
			break
		}
		y = m.Resume(y, step)
	}
	if x != y {
		t.Fatalf("retained stopped timers: %v", m.Check(y))
	}
	m.Search(t, schedtest.Options{Verify: true})
}

func TestCollectContextStop(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		ctx, cancel := context.WithCancel(context.Background())
		s.Go("timer", func(a *schedtest.Actor) {
			defer cancel()
			tm := time.NewTimer(time.Hour)
			stop := context.AfterFunc(ctx, func() { panic("stopped callback") })
			defer stop()
			tm.Stop()
			a.Step("collect")
			other := context.AfterFunc(ctx, func() {})
			if !other() || other() {
				panic("stopped wrong callback")
			}
		})
	}, schedtest.Options{})
}

func TestCollectPendingContextCallback(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("timer", func(a *schedtest.Actor) {
			ctx, cancel := context.WithCancel(context.Background())
			fired := make(chan struct{})
			context.AfterFunc(ctx, func() { close(fired) })
			a.Step("collect")
			cancel()
			<-fired
		})
	}, schedtest.Options{})
}

func TestContextTail(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		parent, cancel := context.WithCancel(context.Background())
		s.Go("", func(a *schedtest.Actor) {
			ctx, stop := context.WithCancel(parent)
			stop()
			if ctx.Err() != context.Canceled {
				panic("live child")
			}
			child, release := context.WithCancel(parent)
			defer release()
			a.Step("relocate")
			expired, finish := context.WithTimeout(child, -1)
			defer finish()
			other, done := context.WithCancel(context.WithValue(child, "key", "value"))
			defer done()
			cancel()
			if expired.Err() != context.DeadlineExceeded || child.Err() != context.Canceled || other.Err() != context.Canceled {
				panic("lost context")
			}
			after, end := context.WithCancel(other)
			defer end()
			if after.Err() != context.Canceled {
				panic("missed cancellation")
			}
		})
	}, schedtest.Options{})
}

func TestCanStopCallback(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		ctx, cancel := context.WithCancel(context.Background())
		stop := context.AfterFunc(ctx, func() { panic("stopped callback") })
		s.Go("probe", func(a *schedtest.Actor) {
			defer cancel()
			if !s.Can(stop) || !s.Can(func() bool { return stop() }) || !stop() {
				a.Fatal("lost callback")
			}
			a.Step("stopped")
			if s.Can(stop) || s.Can(func() bool { return stop() }) {
				a.Fatal("stopped twice")
			}
		})
	}, schedtest.Options{})
}

func TestReadOnlyStopCallback(t *testing.T) {
	for i := range 7 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			stop := context.AfterFunc(context.Background(), func() {})
			switch i {
			case 0:
				s.Invariant(stop)
			case 1:
				s.Invariant(func() bool { return stop() })
			case 2:
				s.Eventually(stop)
			case 3:
				s.Cover("stop", stop)
			case 4:
				schedtest.Transition(s, stop, func(bool, bool) bool { return true })
			case 5:
				s.LeadsTo("stop", stop, func() bool { return true })
			case 6:
				s.Invariant(stop)
				slots := make([]int, 2)
				for id := range slots {
					s.Go("worker", func(*schedtest.Actor) { slots[id]++ })
				}
				schedtest.Lanes(s, 0, slots)
				return
			}
			s.Go("test", func(*schedtest.Actor) {})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if err == nil || !strings.Contains(err.Error(), "context.AfterFunc stop in invariant") {
			t.Errorf("case %d: %v", i, err)
		}
	}
}

// Return both handles so callers can keep either one or neither.
func cancelPair(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(parent)
}

func timeoutPair() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), time.Second)
}

func TestCollectUnusedContexts(t *testing.T) {
	m, err := (schedtest.ModelConfig{MaxHeapWords: 1024}).Compile(func(s *schedtest.Scenario) {
		s.Go("discard", func(a *schedtest.Actor) {
			for range 100 {
				cancelPair(context.Background())
				parent, _ := cancelPair(context.TODO())
				child, _ := cancelPair(context.WithValue(parent, "key", 1))
				context.AfterFunc(child, func() { panic("not canceled") })
				cancelPair(context.WithoutCancel(child))
				a.Step("drop")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
}

func TestCollectUnusedContextState(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("drop", func(a *schedtest.Actor) {
			if a.Choose("create", 2) != 0 {
				cancelPair(context.Background())
			}
			a.Step("done")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	start := m.Resume(m.Initial, schedtest.Choice{})
	x := m.Resume(start, schedtest.Choice{})
	y := m.Resume(start, schedtest.Choice{Variant: 1})
	if x != y {
		t.Fatalf("unused context distinguished states %v and %v", x, y)
	}
}

func TestCollectLiveContexts(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("keep", func(a *schedtest.Actor) {
			cancelPair(context.Background())
			parent, cancel := context.WithCancel(context.Background())
			cancelPair(context.TODO())
			child, _ := cancelPair(context.WithValue(parent, "key", 1))
			done := child.Done()
			fired := make(chan struct{})
			context.AfterFunc(child, func() { close(fired) })
			detached, _ := cancelPair(context.WithoutCancel(parent))
			stop := context.AfterFunc(detached, func() { panic("detached") })
			timer, _ := timeoutPair()
			expired := timer.Done()
			a.Step("collect")
			cancel()
			<-done
			<-fired
			if !stop() {
				a.Fatal("lost stop handle")
			}
			<-expired
		})
	}, schedtest.Options{})
}

func TestCollectContextLanes(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		for id := range worker(2) {
			parent, cancel := context.WithCancel(context.Background())
			s.Go("worker", func(a *schedtest.Actor) {
				cancelPair(context.Background())
				child, _ := cancelPair(parent)
				done := child.Done()
				cancelPair(context.TODO())
				a.Step("drop")
				cancel()
				<-done
				slots[id]++
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
}

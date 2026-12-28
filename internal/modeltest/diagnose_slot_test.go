package modeltest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func traceChild[T ~int](p *T, i int) func() {
	return func() {
		if i == 0 {
			if *p != 0 {
				panic("unexpected initial value")
			}
		} else {
			*p = 2
		}
	}
}

func TestReusedSlotHistory(t *testing.T) {
	type counter = int
	for _, timer := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Interpret: useInterpreter, SharedMemory: true, Goroutines: 1}
		m, err := schedtest.CompileCaseWithConfig(cfg, timer, func(s *schedtest.Scenario, timer bool) {
			var x counter
			s.Go("parent", func(*schedtest.Actor) {
				// Reserve the deadline propagation slot after the timer slots.
				_, cancel := context.WithCancel(context.Background())
				defer cancel()
				var wg sync.WaitGroup
				for i := range 2 {
					if i != 0 {
						x = 1
					}
					f := traceChild(&x, i)
					if timer {
						wg.Add(1)
						time.AfterFunc(time.Second, func() { f(); wg.Done() })
					} else {
						wg.Go(f)
					}
					wg.Wait()
				}
				panic("stop")
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		var f *schedtest.Failure
		if !errors.As(err, &f) {
			t.Fatal(err)
		}
		var start, children int
		for _, e := range f.Events {
			switch {
			case e.Choice.Actor < 0 || e.Choice.Label == "WaitGroup.Go":
				start = e.Step
			case e.Choice.Label == "go" || e.Choice.Label == "timer":
				children++
				if start == 0 || !slices.Equal(e.Causes, []int{start}) {
					t.Errorf("step %d causes %v, want launch step %d", e.Step, e.Causes, start)
				}
			}
			if strings.Contains(strings.Join(e.Sync, " "), "overwritten at step") {
				t.Error("inherited read from previous slot occupant", e)
			}
		}
		if children != 2 {
			t.Fatalf("got %d launches in %v", children, f.Events)
		}
	}
}

// A mutex can stay locked after its acquirer exits. A new goroutine
// in the same slot must not appear to be waiting on itself.
func TestReusedSlotAcquirer(t *testing.T) {
	for _, timer := range []bool{false, true} {
		cfg := schedtest.ModelConfig{Interpret: useInterpreter, SharedMemory: true, Goroutines: 1}
		m, err := schedtest.CompileCaseWithConfig(cfg, timer, func(s *schedtest.Scenario, timer bool) {
			var mu sync.Mutex
			s.Go("parent", func(*schedtest.Actor) {
				var wg sync.WaitGroup
				for range 2 {
					if timer {
						wg.Add(1)
						time.AfterFunc(time.Second, func() { mu.Lock(); wg.Done() })
					} else {
						wg.Go(func() { mu.Lock() })
					}
					wg.Wait()
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok {
			t.Fatal(err)
		}
		var acquired, blocked int
		for _, e := range f.Events {
			if e.Choice.Label == "lock" {
				acquired = e.Choice.Actor
			}
		}
		for _, e := range f.WaitFor {
			if e.Operation == "Mutex.Lock" {
				blocked = e.Actor
				if e.AcquiredBy != -1 {
					t.Errorf("timer=%t inherited stale lock: %v", timer, e)
				}
			}
		}
		if acquired == 0 || acquired != blocked {
			t.Errorf("timer=%t expected the same slot, acquired %d blocked %d: %v", timer, acquired, blocked, f)
		}
	}
}

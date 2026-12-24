package modeltest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// startStop starts something unless it was stopped. In Go, stop can run to
// its end between the check and start, which then comes after quiet. Each
// check below reads the state that stop changes in another way.
func startStop(s *schedtest.Scenario, check func() bool, stop func()) {
	var quiet atomic.Bool
	started := make(chan int)
	s.Go("start", func(a *schedtest.Actor) {
		// With SharedMemory, reading the captured variable is a step.
		ch := started
		if check() {
			close(ch)
			if quiet.Load() {
				a.Fatal("started after quiet")
			}
		}
	})
	s.Go("stop", func(*schedtest.Actor) {
		stop()
		if !isClosed(started) {
			quiet.Store(true)
		}
	})
}

func isClosed(ch chan int) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

//schedtest:requires !hasKey(m)
func withoutKey(m *sync.Map) {}

func hasKey(m *sync.Map) bool {
	_, ok := m.Load("key")
	return ok
}

//schedtest:requires !mu.Locked()
func afterUnlock(mu *sync.Mutex) {}

//schedtest:requires mu.Readers() == 0
func afterRUnlock(mu *sync.RWMutex) {}

//schedtest:requires wg.Count() == 0
func afterDone(wg *sync.WaitGroup) {}

//schedtest:requires once.Done()
func afterOnce(once *sync.Once) {}

// whenSet runs after in a second actor once it sees the flag that first
// sets.
func whenSet(s *schedtest.Scenario, first func(flag *atomic.Bool), after func(a *schedtest.Actor)) {
	var flag atomic.Bool
	s.Go("first", func(*schedtest.Actor) { first(&flag) })
	s.Go("after", func(a *schedtest.Actor) {
		if flag.Load() {
			after(a)
		}
	})
}

// lostWakeup checks a flag that wake sets without the lock, so it can miss
// both the flag and the notification.
func lostWakeup(s *schedtest.Scenario, l sync.Locker, wake func(*sync.Cond)) {
	var ready atomic.Bool
	c := sync.NewCond(l)
	s.Go("waiter", func(*schedtest.Actor) {
		c.L.Lock()
		if !ready.Load() {
			c.Wait()
		}
		c.L.Unlock()
	})
	s.Go("waker", func(*schedtest.Actor) {
		ready.Store(true)
		wake(c)
	})
}

// twoWaiters steps while it holds the lock that Wait took again.
func twoWaiters(s *schedtest.Scenario, waiter, waker sync.Locker, limit int) {
	c := sync.NewCond(waiter)
	ready := false
	var inside atomic.Int32
	s.Group("waiter", 2, func(a *schedtest.Actor) {
		c.L.Lock()
		for !ready {
			c.Wait()
		}
		if inside.Add(1) > int32(limit) {
			a.Fatal("two inside")
		}
		a.Step("inside")
		inside.Add(-1)
		c.L.Unlock()
	})
	s.Go("waker", func(*schedtest.Actor) {
		waker.Lock()
		ready = true
		c.Broadcast()
		waker.Unlock()
	})
}

// stopTooEarly announces workers before it adds them to the wait group, so
// Wait can return while they run.
func stopTooEarly(s *schedtest.Scenario, start func(wg *sync.WaitGroup, work func())) {
	var done atomic.Bool
	var wg sync.WaitGroup
	whenSet(s, func(started *atomic.Bool) {
		started.Store(true)
		start(&wg, func() { done.Store(true) })
	}, func(a *schedtest.Actor) {
		wg.Wait()
		if !done.Load() {
			a.Fatal("stopped early")
		}
	})
}

// lateStop resets a stopped timer once an actor says it is about to stop
// it, and then waits for the timer.
func lateStop(s *schedtest.Scenario, c <-chan time.Time, stop func(closing *atomic.Bool), reset func()) {
	whenSet(s, stop, func(*schedtest.Actor) {
		reset()
		<-c
	})
}

// lateReset resets a timer or ticker that another actor stops once it sees
// that the reset is near.
func lateReset(s *schedtest.Scenario, c <-chan time.Time, stop, reset func()) {
	stopped := make(chan int)
	whenSet(s, func(near *atomic.Bool) {
		near.Store(true)
		reset()
	}, func(*schedtest.Actor) {
		stop()
		close(stopped)
	})
	s.Go("use", func(a *schedtest.Actor) {
		<-stopped
		select {
		case <-c:
			a.Fatal("runs after stop")
		case <-time.After(time.Minute):
		}
	})
}

// stopCallback cancels a context once another actor is about to stop its
// callback.
func stopCallback(s *schedtest.Scenario, stop func(closing *atomic.Bool, stop func() bool)) {
	ctx, cancel := context.WithCancel(context.Background())
	var ran atomic.Bool
	f := context.AfterFunc(ctx, func() { ran.Store(true) })
	whenSet(s, func(closing *atomic.Bool) { stop(closing, f) }, func(a *schedtest.Actor) {
		cancel()
		a.Step("callback")
		if ran.Load() {
			a.Fatal("ran after closing")
		}
	})
}

// TestLitmus lists small programs that go wrong in one of the schedules Go
// allows and requires the interpreter to find it, with every reduction. A
// program without a failure must pass.
func TestLitmus(t *testing.T) {
	const late = "started after quiet"
	for _, tc := range []struct {
		name    string
		failure string
		config  schedtest.ModelConfig
		setup   func(*schedtest.Scenario)
	}{
		{name: "load then close", failure: late, setup: func(s *schedtest.Scenario) {
			var stopped atomic.Bool
			startStop(s, func() bool { return !stopped.Load() }, func() { stopped.Store(true) })
		}},
		{name: "plain load then close", failure: late, config: schedtest.ModelConfig{SharedMemory: true}, setup: func(s *schedtest.Scenario) {
			stopped := false
			startStop(s, func() bool { return !stopped }, func() { stopped = true })
		}},
		{name: "joined error then close", failure: late, config: schedtest.ModelConfig{SharedMemory: true}, setup: func(s *schedtest.Scenario) {
			j := errors.Join(io.EOF)
			children := j.(interface{ Unwrap() []error }).Unwrap()
			closed := make(chan int)
			s.Go("reader", func(a *schedtest.Actor) {
				e, ch := j, closed
				a.Step("ready")
				if errors.Is(e, io.EOF) {
					close(ch)
				}
			})
			s.Go("writer", func(a *schedtest.Actor) {
				children[0] = io.ErrUnexpectedEOF
				if !isClosed(closed) {
					a.Step("wrote")
					if isClosed(closed) {
						a.Fatal(late)
					}
				}
			})
		}},
		{name: "failed CAS then close", failure: late, setup: func(s *schedtest.Scenario) {
			var stopped atomic.Bool
			startStop(s, func() bool { return !stopped.CompareAndSwap(true, true) }, func() { stopped.Store(true) })
		}},
		{name: "failed TryLock then close", failure: late, setup: func(s *schedtest.Scenario) {
			var mu sync.Mutex
			mu.Lock()
			startStop(s, func() bool { return !mu.TryLock() }, mu.Unlock)
		}},
		{name: "failed TryRLock then close", failure: late, setup: func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			mu.Lock()
			startStop(s, func() bool { return !mu.TryRLock() }, func() { mu.Unlock() })
		}},
		{name: "default then close", failure: late, setup: func(s *schedtest.Scenario) {
			stopped := make(chan int)
			startStop(s, func() bool { return !isClosed(stopped) }, func() { close(stopped) })
		}},
		{name: "len then close", failure: late, setup: func(s *schedtest.Scenario) {
			stopped := make(chan int, 1)
			startStop(s, func() bool { return len(stopped) == 0 }, func() { stopped <- 1 })
		}},
		{name: "sync.Map.Load then close", failure: late, setup: func(s *schedtest.Scenario) {
			var m sync.Map
			startStop(s, func() bool { return !hasKey(&m) }, func() { m.Store("key", 1) })
		}},
		{name: "harmless contract before close", failure: late, setup: func(s *schedtest.Scenario) {
			var stopped atomic.Bool
			var m sync.Map
			startStop(s, func() bool {
				ok := !stopped.Load()
				withoutKey(&m)
				return ok
			}, func() { stopped.Store(true) })
		}},
		{name: "context.Err then close", failure: late, setup: func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			startStop(s, func() bool { return ctx.Err() == nil }, func() { cancel() })
		}},
		{name: "clock then close", failure: late, setup: func(s *schedtest.Scenario) {
			end := time.Now().Add(time.Second)
			startStop(s, func() bool { return time.Now().Before(end) }, func() { time.Sleep(time.Second) })
		}},
		{name: "load then cancel", failure: "canceled after quiet", setup: func(s *schedtest.Scenario) {
			var stopped, quiet atomic.Bool
			ctx, cancel := context.WithCancel(context.Background())
			s.Go("start", func(a *schedtest.Actor) {
				if !stopped.Load() {
					cancel()
					if quiet.Load() {
						a.Fatal("canceled after quiet")
					}
				}
			})
			s.Go("stop", func(*schedtest.Actor) {
				stopped.Store(true)
				if ctx.Err() == nil {
					quiet.Store(true)
				}
			})
		}},
		{name: "load then Unlock", failure: "held", setup: func(s *schedtest.Scenario) {
			var mu sync.Mutex
			var stopped, busy atomic.Bool
			s.Go("holder", func(a *schedtest.Actor) {
				mu.Lock()
				ok := !stopped.Load()
				mu.Unlock()
				if ok && busy.Load() {
					a.Fatal("held")
				}
			})
			s.Go("try", func(*schedtest.Actor) {
				stopped.Store(true)
				if !mu.TryLock() {
					busy.Store(true)
				}
			})
		}},

		{name: "Wait before the next Add", failure: "busy", setup: func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			var busy atomic.Bool
			s.Go("worker", func(*schedtest.Actor) {
				wg.Add(1)
				busy.Store(true)
				busy.Store(false)
				wg.Done()
			})
			s.Go("waiter", func(a *schedtest.Actor) {
				wg.Wait()
				if busy.Load() {
					a.Fatal("busy")
				}
			})
		}},
		{name: "lost broadcast", failure: "deadlock", setup: func(s *schedtest.Scenario) {
			lostWakeup(s, new(sync.Mutex), (*sync.Cond).Broadcast)
		}},
		{name: "lost signal", failure: "deadlock", setup: func(s *schedtest.Scenario) {
			lostWakeup(s, new(sync.Mutex), (*sync.Cond).Signal)
		}},
		{name: "lost wakeup on an RWMutex", failure: "deadlock", setup: func(s *schedtest.Scenario) {
			lostWakeup(s, new(sync.RWMutex), (*sync.Cond).Broadcast)
		}},
		{name: "broadcast before close", failure: "deadlock", setup: func(s *schedtest.Scenario) {
			var mu sync.Mutex
			c := sync.NewCond(&mu)
			done := make(chan int)
			s.Go("waker", func(*schedtest.Actor) {
				c.Broadcast()
				close(done)
			})
			s.Go("waiter", func(*schedtest.Actor) {
				mu.Lock()
				if !isClosed(done) {
					c.Wait()
				}
				mu.Unlock()
			})
		}},
		{name: "store before Wait", failure: "held", setup: func(s *schedtest.Scenario) {
			var mu sync.Mutex
			c := sync.NewCond(&mu)
			var flag atomic.Bool
			done := false
			s.Go("waiter", func(*schedtest.Actor) {
				mu.Lock()
				for !done {
					flag.Store(true)
					c.Wait()
				}
				mu.Unlock()
			})
			s.Go("waker", func(a *schedtest.Actor) {
				if !flag.Load() {
					mu.Lock()
				} else if !mu.TryLock() {
					a.Fatal("held")
				}
				done = true
				c.Signal()
				mu.Unlock()
			})
		}},
		{name: "Unlock before Broadcast", failure: "woken early", setup: func(s *schedtest.Scenario) {
			var mu sync.Mutex
			c := sync.NewCond(&mu)
			ready, late := false, false
			checked := make(chan int)
			s.Go("waker", func(*schedtest.Actor) {
				mu.Lock()
				ready = true
				mu.Unlock()
				c.Broadcast()
				<-checked
				mu.Lock()
				late = true
				c.Broadcast()
				mu.Unlock()
			})
			s.Go("waiter", func(a *schedtest.Actor) {
				mu.Lock()
				defer mu.Unlock()
				close(checked)
				if ready {
					c.Wait()
					if !late {
						a.Fatal("woken early")
					}
				}
			})
		}},
		{name: "two waiters on an RWMutex", setup: func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			twoWaiters(s, &mu, &mu, 1)
		}},
		{name: "two waiters on an RLocker", setup: func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			twoWaiters(s, mu.RLocker(), &mu, 2)
		}},
		{name: "two waiters on a custom Locker", setup: func(s *schedtest.Scenario) {
			l := new(spinLock)
			twoWaiters(s, l, l, 1)
		}},

		{name: "AfterFunc then close", failure: "open", setup: func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			ch := make(chan int)
			s.Go("", func(a *schedtest.Actor) {
				context.AfterFunc(ctx, func() {
					if !isClosed(ch) {
						panic("open")
					}
				})
				close(ch)
			})
		}},
		{name: "zero timer then close", failure: "open", setup: func(s *schedtest.Scenario) {
			ch := make(chan int)
			s.Go("", func(*schedtest.Actor) {
				time.AfterFunc(0, func() {
					if !isClosed(ch) {
						panic("open")
					}
				})
				close(ch)
			})
		}},
		{name: "timer reset to zero then close", failure: "open", setup: func(s *schedtest.Scenario) {
			ch := make(chan int)
			tm := time.NewTimer(time.Hour)
			tm.Stop()
			s.Go("reset", func(*schedtest.Actor) {
				tm.Reset(0)
				close(ch)
			})
			s.Go("wait", func(a *schedtest.Actor) {
				<-tm.C
				if !isClosed(ch) {
					a.Fatal("open")
				}
			})
		}},

		{name: "store then Add", failure: "stopped early", setup: func(s *schedtest.Scenario) {
			stopTooEarly(s, func(wg *sync.WaitGroup, work func()) {
				wg.Add(1)
				work()
				wg.Done()
			})
		}},
		{name: "store then Add in a function value", failure: "stopped early", setup: func(s *schedtest.Scenario) {
			stopTooEarly(s, func(wg *sync.WaitGroup, work func()) {
				add := func(f func(int)) { f(1) }
				add(func(n int) { wg.Add(n) })
				work()
				wg.Done()
			})
		}},
		{name: "store then WaitGroup.Go", failure: "stopped early", setup: func(s *schedtest.Scenario) {
			stopTooEarly(s, func(wg *sync.WaitGroup, work func()) { wg.Go(work) })
		}},
		{name: "Wait then close", failure: "used after close", setup: func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			var closed atomic.Bool
			done := make(chan int)
			s.Go("stop", func(*schedtest.Actor) {
				wg.Wait()
				close(done)
				closed.Store(true)
			})
			s.Go("use", func(a *schedtest.Actor) {
				wg.Add(1)
				defer wg.Done()
				if !isClosed(done) && closed.Load() {
					a.Fatal("used after close")
				}
			})
		}},
		{name: "Add before the store", setup: func(s *schedtest.Scenario) {
			var started, done atomic.Bool
			var wg sync.WaitGroup
			s.Go("start", func(*schedtest.Actor) {
				wg.Add(1)
				started.Store(true)
				done.Store(true)
				wg.Done()
			})
			s.Go("stop", func(a *schedtest.Actor) {
				if started.Load() {
					wg.Wait()
					if !done.Load() {
						a.Fatal("stopped early")
					}
				}
			})
		}},
		{name: "store then stop", failure: "ran after closing", setup: func(s *schedtest.Scenario) {
			stopCallback(s, func(closing *atomic.Bool, stop func() bool) {
				closing.Store(true)
				stop()
			})
		}},
		{name: "store then deferred stop", failure: "ran after closing", setup: func(s *schedtest.Scenario) {
			stopCallback(s, func(closing *atomic.Bool, stop func() bool) {
				defer stop()
				closing.Store(true)
			})
		}},
		{name: "store then Timer.Stop", failure: "deadlock", setup: func(s *schedtest.Scenario) {
			tm := time.NewTimer(time.Hour)
			tm.Stop()
			lateStop(s, tm.C, func(closing *atomic.Bool) {
				closing.Store(true)
				tm.Stop()
			}, func() { tm.Reset(time.Second) })
		}},
		{name: "store then deferred Timer.Stop", failure: "deadlock", setup: func(s *schedtest.Scenario) {
			tm := time.NewTimer(time.Hour)
			tm.Stop()
			lateStop(s, tm.C, func(closing *atomic.Bool) {
				defer tm.Stop()
				closing.Store(true)
			}, func() { tm.Reset(time.Second) })
		}},
		{name: "store then Ticker.Stop", failure: "deadlock", setup: func(s *schedtest.Scenario) {
			tick := time.NewTicker(time.Hour)
			tick.Stop()
			lateStop(s, tick.C, func(closing *atomic.Bool) {
				stop := tick.Stop
				closing.Store(true)
				stop()
			}, func() { tick.Reset(time.Second) })
		}},
		{name: "store then deferred Ticker.Stop", failure: "deadlock", setup: func(s *schedtest.Scenario) {
			tick := time.NewTicker(time.Hour)
			tick.Stop()
			lateStop(s, tick.C, func(closing *atomic.Bool) {
				defer tick.Stop()
				closing.Store(true)
			}, func() { tick.Reset(time.Second) })
		}},
		{name: "timer started and stopped", setup: func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				stop := context.AfterFunc(ctx, func() {})
				if !stop() || !time.NewTimer(time.Second).Stop() {
					panic("expired")
				}
			})
		}},
		{name: "store then Timer.Reset", failure: "runs after stop", setup: func(s *schedtest.Scenario) {
			tm := time.NewTimer(time.Hour)
			tm.Stop()
			lateReset(s, tm.C, func() { tm.Stop() }, func() { tm.Reset(time.Second) })
		}},
		{name: "store then Ticker.Reset", failure: "runs after stop", setup: func(s *schedtest.Scenario) {
			tick := time.NewTicker(time.Hour)
			tick.Stop()
			lateReset(s, tick.C, tick.Stop, func() { tick.Reset(time.Second) })
		}},

		{name: "contract sees a held Mutex", failure: "afterUnlock requires", setup: func(s *schedtest.Scenario) {
			var mu sync.Mutex
			whenSet(s, func(flag *atomic.Bool) {
				mu.Lock()
				flag.Store(true)
				mu.Unlock()
			}, func(*schedtest.Actor) { afterUnlock(&mu) })
		}},
		{name: "contract sees a reader", failure: "afterRUnlock requires", setup: func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			whenSet(s, func(flag *atomic.Bool) {
				mu.RLock()
				defer mu.RUnlock()
				flag.Store(true)
			}, func(*schedtest.Actor) { afterRUnlock(&mu) })
		}},
		{name: "contract sees a counter before Done", failure: "afterDone requires", setup: func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			wg.Add(1)
			whenSet(s, func(flag *atomic.Bool) {
				flag.Store(true)
				wg.Done()
			}, func(*schedtest.Actor) { afterDone(&wg) })
		}},
		{name: "contract sees a counter before WaitGroup.Go ends", failure: "afterDone requires", setup: func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			var flag atomic.Bool
			s.Go("", func(*schedtest.Actor) {
				wg.Go(func() { flag.Store(true) })
				if flag.Load() {
					afterDone(&wg)
				}
			})
		}},
		{name: "contract sees a running Once", failure: "afterOnce requires", setup: func(s *schedtest.Scenario) {
			var once sync.Once
			whenSet(s, func(flag *atomic.Bool) {
				once.Do(func() { flag.Store(true) })
			}, func(*schedtest.Actor) { afterOnce(&once) })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configs := []schedtest.ModelConfig{tc.config}
			if !tc.config.SharedMemory {
				tc.config.SharedMemory = true
				configs = append(configs, tc.config)
			}
			for _, cfg := range configs {
				m, err := cfg.Compile(tc.setup)
				if err != nil {
					t.Fatal(err)
				}
				for _, opts := range []schedtest.Options{
					{},
					{Reduction: schedtest.ReductionPartialOrder},
					{Reduction: schedtest.ReductionDynamicOrder},
					{Reduction: schedtest.ReductionDPOR},
					{Auto: true},
				} {
					_, err := m.Explore(opts)
					if tc.failure == "" && err != nil || tc.failure != "" && (err == nil || !strings.Contains(err.Error(), tc.failure)) {
						t.Errorf("shared memory %v, reduction %v, auto %v: want %q, got %v", cfg.SharedMemory, opts.Reduction, opts.Auto, tc.failure, err)
					}
				}
			}
		})
	}
}

// closingError closes a channel in its Error method.
type closingError struct{ ch chan int }

func (e closingError) Error() string { close(e.ch); return "closed" }

// bulkThenClose reaches shared memory without loading a variable first and
// then closes a channel.
// The first two operations read no memory.
func bulkThenClose(s *schedtest.Scenario) {
	ops := []string{
		"nothing", "length of a slice", "map lookup", "map update", "map length", "map delete", "map clear",
		"map range", "copy", "append", "clear", "string", "slices.Contains", "slices.Grow",
		"strings.Join", "errors.Join", "fmt.Sprint",
		"errors.As", "errors.As wrapped", "fmt.Sprint of an error",
		"join.Error", "errors.Is joined", "errors.As joined",
	}
	sharedMap, sharedInts, sharedBytes, sharedCh := map[int]int{1: 1}, []int{0, 1}, []byte("a"), make(chan int)
	sharedTexts, sharedErrors, sharedValues := []string{"a"}, []error{io.EOF}, []any{1}
	var sharedErr, sharedWrapped error = valueError{"a"}, &wrapError{valueError{"a"}}
	var sharedTarget valueError
	sharedJoin := errors.Join(io.EOF)
	sharedClosing := []any{closingError{sharedCh}}
	s.Go("", func(a *schedtest.Actor) {
		m, x, b, ch := sharedMap, sharedInts, sharedBytes, sharedCh
		texts, errs, values := sharedTexts, sharedErrors, sharedValues
		err, wrapped, target := sharedErr, sharedWrapped, &sharedTarget
		closing, joined := sharedClosing, sharedJoin
		op := ops[a.ChooseNamed("operation", ops)]
		a.Step("ready")
		switch op {
		case "nothing":
		case "length of a slice":
			_ = len(x)
		case "map lookup":
			_ = m[1]
		case "map update":
			m[1] = 2
		case "map length":
			_ = len(m)
		case "map delete":
			delete(m, 1)
		case "map clear":
			clear(m)
		case "map range":
			for range m {
			}
		case "copy":
			copy(x, x[1:])
		case "append":
			_ = append(x[:0], x[1:]...)
		case "clear":
			clear(x)
		case "string":
			_ = string(b)
		case "slices.Contains":
			_ = slices.Contains(x, 1)
		case "slices.Grow":
			_ = slices.Grow(x, 4)
		case "strings.Join":
			_ = strings.Join(texts, ",")
		case "errors.Join":
			_ = errors.Join(errs...)
		case "fmt.Sprint":
			_ = fmt.Sprint(values...)
		case "errors.As":
			errors.As(err, target)
		case "errors.As wrapped":
			errors.As(wrapped, target)
		case "join.Error":
			_ = joined.Error()
		case "errors.Is joined":
			_ = errors.Is(joined, io.EOF)
		case "errors.As joined":
			errors.As(joined, target)
		case "fmt.Sprint of an error":
			_ = fmt.Sprintf("%v", closing...)
		default:
			a.Fatal("unknown operation")
		}
		close(ch)
	})
}

// TestBulkThenClose checks that with SharedMemory a close gets a switch
// point after an operation on a map, a slice or bytes or an assignment by
// errors.As, as after a load or store.
func TestBulkThenClose(t *testing.T) {
	m, err := schedtest.ModelConfig{SharedMemory: true}.Compile(bulkThenClose)
	if err != nil {
		t.Fatal(err)
	}
	// until runs the actor up to a gate and returns its number of choices.
	until := func(state schedtest.ModelState, want string) (schedtest.ModelState, int) {
		for {
			gate, n := m.Offer(state, 0)
			if gate == want {
				return state, n
			}
			state = m.Resume(state, schedtest.Choice{Actor: 0})
		}
	}
	state, n := until(m.Initial, "operation")
	for op := range n {
		end, _ := until(m.Resume(state, schedtest.Choice{Actor: 0, Variant: op}), "ready")
		end = m.Resume(end, schedtest.Choice{Actor: 0})
		if err := m.Check(end); err != nil {
			t.Fatal(err)
		}
		want := "close"
		if op < 2 {
			want = ""
		}
		gate, _ := m.Offer(end, 0)
		for gate == "read" {
			// errors.As calls an Unwrap method that loads a field.
			end = m.Resume(end, schedtest.Choice{Actor: 0})
			gate, _ = m.Offer(end, 0)
		}
		if gate != want {
			t.Errorf("operation %d: the actor stops at %q, want %q", op, gate, want)
		}
	}
}

//schedtest:requires len(ch) == 0
func whileEmpty(ch chan int) {}

// joinedClose runs op and then a close.
func joinedClose(s *schedtest.Scenario, op string) {
	ch, closed := make(chan int), make(chan int)
	close(closed)
	s.Go("", func(a *schedtest.Actor) {
		var mu sync.Mutex
		var rw sync.RWMutex
		var wg sync.WaitGroup
		var flag atomic.Bool
		switch op {
		case "nothing":
		case "Step":
			a.Step("x")
		case "Mutex.Lock":
			mu.Lock()
		case "RWMutex.Lock":
			rw.Lock()
		case "RWMutex.RLock":
			rw.RLock()
		case "WaitGroup.Wait":
			wg.Wait()
		case "receive from a closed channel":
			<-closed
		case "contract":
			whileEmpty(ch)
		case "Mutex.Unlock":
			mu.Lock()
			mu.Unlock()
		case "load":
			flag.Load()
		default:
			a.Fatal("unknown operation")
		}
		close(ch)
	})
}

// TestJoinedClose checks which operations leave a following close in their
// step because no other actor can tell the difference. The first step
// starts the actor.
func TestJoinedClose(t *testing.T) {
	for op, steps := range map[string]int{
		"nothing": 1, "contract": 1,
		"Step": 2, "Mutex.Lock": 2, "RWMutex.Lock": 2, "RWMutex.RLock": 2, "receive from a closed channel": 2,
		"Mutex.Unlock": 3, "load": 3, "WaitGroup.Wait": 3,
	} {
		m, err := schedtest.CompileCase(op, joinedClose)
		if err != nil {
			t.Fatal(err)
		}
		st, err := m.Explore(schedtest.Options{})
		if err != nil || st.Steps != steps {
			t.Errorf("%s: got %d steps and %v, want %d steps", op, st.Steps, err, steps)
		}
	}
}

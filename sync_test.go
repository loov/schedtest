package schedtest_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/machine"
)

// TestWakeOrders checks both arrival and wake orders under Signal and
// Broadcast.
func TestWakeOrders(t *testing.T) {
	for _, signal := range []bool{false, true} {
		var arrival, wake string
		orders := make(map[string]bool)
		stats := schedtest.Search(t, func(r *schedtest.Scheduler) {
			arrival, wake = "", ""
			mu := r.NewMutex("queue")
			ready := mu.NewCond("ready")
			both := make(chan struct{})
			for i := range 2 {
				r.Go(func(a *schedtest.Actor) {
					mu.Lock(a)
					defer mu.Unlock()
					arrival += fmt.Sprint(i)
					if len(arrival) == 2 {
						close(both)
					}
					ready.Wait(a)
					wake += fmt.Sprint(i)
					if signal {
						ready.Signal(a)
					}
				})
			}
			r.Go(func(a *schedtest.Actor) {
				<-both
				mu.Lock(a)
				defer mu.Unlock()
				if signal {
					ready.Signal(a)
				} else {
					ready.Broadcast()
				}
			})
			r.State = func(s *schedtest.State) { s.Add("arrival", arrival); s.Add("wake", wake) }
		}, schedtest.Options{Trace: func(_ []schedtest.Choice) {
			orders[arrival+"/"+wake] = true
		}})
		if stats.Runs != 4 || len(orders) != 4 {
			t.Fatal(signal, stats, orders)
		}
	}
}

// TestGather checks that the reader waits for both columns before reusing a
// row slot, even when a writer arrives early for the next row.
func TestGather(t *testing.T) {
	var completed int
	stats := schedtest.Search(t, func(r *schedtest.Scheduler) {
		mu := r.NewMutex("row")
		freed, ready := mu.NewCond("freed"), mu.NewCond("ready")
		var g struct {
			Row, Count int
			Next, Data [2]int
		}
		for i := range 2 {
			r.Go(func(a *schedtest.Actor) {
				for g.Next[i] < 2 {
					mu.Lock(a)
					for g.Next[i] > g.Row {
						freed.Wait(a)
					}
					g.Data[i] = g.Next[i]
					g.Next[i]++
					g.Count++
					if g.Count == 2 {
						ready.Broadcast()
					}
					mu.Unlock()
				}
			})
		}
		r.Go(func(a *schedtest.Actor) {
			for g.Row < 2 {
				mu.Lock(a)
				for g.Count < 2 {
					ready.Wait(a)
				}
				if g.Data != [2]int{g.Row, g.Row} {
					panic("column overwritten")
				}
				g.Count = 0
				g.Row++
				freed.Broadcast()
				mu.Unlock()
			}
			completed++
		})
		r.State = func(s *schedtest.State) { s.Add("g", &g) }
	}, schedtest.Options{})
	if !stats.Complete || completed == 0 || stats.Runs < 2 {
		t.Fatal(stats, completed)
	}
}

// TestSignalSite checks that a failure report places a signal choice at
// the caller's line rather than inside the library.
func TestSignalSite(t *testing.T) {
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		mu := s.NewMutex("queue")
		ready := mu.NewCond("ready")
		waiting := 0
		s.Group("waiter", 2, func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			waiting++
			ready.Wait(a)
		})
		s.Go("signal", func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			if waiting == 2 {
				ready.Signal(a)
				a.Fatal("signalled")
			}
		})
	}, schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "signalled") {
		t.Fatal(err)
	}
	if msg := err.Error(); strings.Contains(msg, " sync.go:") || !strings.Contains(msg, "sync_test.go") {
		t.Fatal(msg)
	}
}

// TestSyncMisuse checks that misuse of controlled primitives fails the path
// with a clear message. Unlock and Wait without the lock also fail in
// package sync, so they count as failures of the program under test.
func TestSyncMisuse(t *testing.T) {
	for _, tc := range []struct {
		want    string
		matches bool
		setup   func(r *schedtest.Scheduler)
	}{
		{"Signal requires its mutex", false, func(r *schedtest.Scheduler) {
			// The waiter holds the lock. The other actor signals without it.
			mu := r.NewMutex("m")
			c := mu.NewCond("c")
			holding := false
			r.Go(func(a *schedtest.Actor) {
				mu.Lock(a)
				holding = true
				a.Step("hold")
				holding = false
				mu.Unlock()
			})
			r.Go(func(a *schedtest.Actor) {
				if a.Step("signal") && holding {
					c.Signal(a)
				}
			})
		}},
		{"Wait requires its mutex", true, func(r *schedtest.Scheduler) {
			c := r.NewMutex("m").NewCond("c")
			r.Go(func(a *schedtest.Actor) { c.Wait(a) })
		}},
		{"sync: unlock of unlocked mutex", true, func(r *schedtest.Scheduler) {
			// A pruned path ends with the first actor holding the lock.
			// Its teardown unlocks twice.
			mu := r.NewMutex("m")
			r.Go(func(a *schedtest.Actor) {
				finished := false
				defer func() {
					if !finished {
						mu.Unlock()
						mu.Unlock()
					}
				}()
				mu.Lock(a)
				a.Step("hold")
				mu.Unlock()
				finished = true
			})
			r.Go(func(a *schedtest.Actor) { a.Step("other") })
			r.State = func(*schedtest.State) {}
		}},
		{"during setup", false, func(r *schedtest.Scheduler) {
			r.Go(func(a *schedtest.Actor) {
				if a.Step("spawn") {
					r.Go(func(a *schedtest.Actor) {})
				}
			})
		}},
		{"during setup", false, func(r *schedtest.Scheduler) {
			r.Go(func(a *schedtest.Actor) {
				if a.Step("mutex") {
					r.NewMutex("late")
				}
			})
		}},
	} {
		t.Run(tc.want, func(t *testing.T) {
			_, err := schedtest.Explore(t, func(s *schedtest.Scenario) { tc.setup(s.Scheduler) }, schedtest.Options{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || f.Matches(err) != tc.matches {
				t.Errorf("want Matches = %v for %v", tc.matches, err)
			}
		})
	}
}

// TestStateMisuse checks that the copyable synchronization primitives
// report the same misuse as package sync.
func TestStateMisuse(t *testing.T) {
	for want, misuse := range map[string]func(){
		"sync: unlock of unlocked mutex":    new(machine.LockState).Unlock,
		"sync: Unlock of unlocked RWMutex":  new(machine.RWLockState).Unlock,
		"sync: RUnlock of unlocked RWMutex": new(machine.RWLockState).RUnlock,
		"sync: negative WaitGroup counter":  new(machine.CounterState).Done,
	} {
		func() {
			defer func() {
				if got := recover(); got != want {
					t.Errorf("got %v, want %q", got, want)
				}
			}()
			misuse()
		}()
	}
}

// TestTeardownCorpus ends passing paths with actors parked in Cond.Wait,
// in the reacquire after a signal and in Lock behind a holder. Their
// deferred Unlock calls must not report misuse, for scenario actors, which
// exit inside the parked call, and for Scheduler actors, which see -1 first.
func TestTeardownCorpus(t *testing.T) {
	type world struct {
		mu    *schedtest.Mutex
		ready *schedtest.Cond
	}
	waiter := func(w *world) func(*schedtest.Actor) {
		return func(a *schedtest.Actor) {
			if !a.Step("start") {
				return
			}
			w.mu.Lock(a)
			defer w.mu.Unlock()
			w.ready.Wait(a)
		}
	}
	// holder keeps the lock until the repeated state prunes the path.
	holder := func(w *world, signal bool) func(*schedtest.Actor) {
		return func(a *schedtest.Actor) {
			if !a.Step("start") {
				return
			}
			w.mu.Lock(a)
			defer w.mu.Unlock()
			if signal {
				w.ready.Signal(a)
			}
			for a.Step("spin") {
			}
		}
	}
	locker := func(w *world) func(*schedtest.Actor) {
		return func(a *schedtest.Actor) {
			if !a.Step("start") {
				return
			}
			w.mu.Lock(a)
			defer w.mu.Unlock()
		}
	}
	for _, tc := range []struct {
		name   string
		actors func(w *world) []func(*schedtest.Actor)
	}{
		{"wait", func(w *world) []func(*schedtest.Actor) {
			return []func(*schedtest.Actor){waiter(w)}
		}},
		{"reacquire", func(w *world) []func(*schedtest.Actor) {
			return []func(*schedtest.Actor){waiter(w), holder(w, true)}
		}},
		{"lock", func(w *world) []func(*schedtest.Actor) {
			return []func(*schedtest.Actor){holder(w, false), locker(w)}
		}},
		{"all", func(w *world) []func(*schedtest.Actor) {
			return []func(*schedtest.Actor){waiter(w), waiter(w), holder(w, true), locker(w)}
		}},
	} {
		setup := func(r *schedtest.Scheduler, spawn func(func(*schedtest.Actor))) {
			w := &world{mu: r.NewMutex("m")}
			w.ready = w.mu.NewCond("ready")
			for _, fn := range tc.actors(w) {
				spawn(fn)
			}
			r.Blocked = func() error { return nil }
			r.State = func(s *schedtest.State) { s.Add("n", 0) }
		}
		t.Run(tc.name+"/scenario", func(t *testing.T) {
			_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
				setup(s.Scheduler, func(fn func(*schedtest.Actor)) { s.Go("", fn) })
			}, schedtest.Options{})
			if err != nil {
				t.Fatal(err)
			}
		})
		t.Run(tc.name+"/run", func(t *testing.T) {
			schedtest.Search(t, func(r *schedtest.Scheduler) {
				setup(r, func(fn func(*schedtest.Actor)) { r.Go(fn) })
			}, schedtest.Options{})
		})
	}
}

func TestCounterStateOverflow(t *testing.T) {
	var count machine.CounterState
	count.Add(1<<31 - 1)
	defer func() {
		if got := recover(); got != "sync: negative WaitGroup counter" || count != -1<<31 {
			t.Fatalf("panic %v, count %d", got, count)
		}
	}()
	count.Add(1)
}

// TestCounterStateWaitGroup compares the counter with sync.WaitGroup for
// deltas around and beyond the range of an int32, which Go truncates.
func TestCounterStateWaitGroup(t *testing.T) {
	deltas := []int64{0, 1, -1, 2, 1<<31 - 1, 1 << 31, 1<<31 + 1, -1 << 31, 1<<32 - 1, 1 << 32, 1<<32 + 1, -1 << 32, 1 - 1<<32}
	panics := func(add func(int), deltas ...int64) (at int) {
		defer func() { _ = recover() }()
		for _, d := range deltas {
			if int64(int(d)) != d {
				return -1 // a 32-bit platform cannot pass it
			}
			add(int(d))
			at++
		}
		return at
	}
	for _, a := range deltas {
		for _, b := range deltas {
			var want sync.WaitGroup
			var got machine.CounterState
			if n, m := panics(want.Add, a, b, -1), panics(got.Add, a, b, -1); n != m {
				t.Errorf("Add(%d), Add(%d), Add(-1): sync.WaitGroup returned %d times, CounterState %d", a, b, n, m)
			}
		}
	}
}

func TestCancelledWaitPreservesHolder(t *testing.T) {
	for _, signal := range []bool{false, true} {
		_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
			mu := s.NewMutex("lock")
			ready := mu.NewCond("ready")
			done := make(chan struct{})
			s.Go("waiter", func(a *schedtest.Actor) {
				mu.Lock(a)
				defer close(done)
				defer mu.Unlock()
				ready.Wait(a)
			})
			s.Go("holder", func(a *schedtest.Actor) {
				mu.Lock(a)
				defer mu.Unlock()
				defer func() {
					<-done
					if signal {
						ready.Signal(a)
					} else {
						ready.Broadcast()
					}
				}()
				a.Step("hold")
			})
		}, schedtest.Options{Schedule: "0,0,1,1"})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestCancelledLockDoesNotHideDoubleUnlock(t *testing.T) {
	for prior, schedule := range []string{"0,0,1", "1,1,0,0"} {
		_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
			mu := s.NewMutex("lock")
			done := make(chan struct{})
			s.Go("holder", func(a *schedtest.Actor) {
				mu.Lock(a)
				defer func() { <-done; mu.Unlock(); mu.Unlock() }()
				a.Step("hold")
			})
			s.Go("waiter", func(a *schedtest.Actor) {
				defer close(done)
				if prior > 0 {
					mu.Lock(a)
					mu.Unlock()
				}
				mu.Lock(a)
				defer mu.Unlock()
			})
		}, schedtest.Options{Schedule: schedule})
		if err == nil || !strings.Contains(err.Error(), "unlock of unlocked mutex") {
			t.Errorf("%s: %v", schedule, err)
		}
	}
}

// A deferred unlock can also span an explicit Unlock and Lock, as in
// the row buffer reader. End the schedule while the second Lock waits.
func TestCancelledRelock(t *testing.T) {
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		mu := s.NewMutex("lock")
		s.Go("reader", func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			mu.Unlock()
			mu.Lock(a)
		})
	}, schedtest.Options{Schedule: "0,0"})
	if err != nil {
		t.Fatal(err)
	}
}

// A cancelled Wait must run the same deferred calls as a completed
// Wait, even if another actor holds the mutex at the end of the path.
func TestCancelledWaitNotifies(t *testing.T) {
	for _, signal := range []bool{false, true} {
		for _, holder := range []bool{false, true} {
			for _, raw := range []bool{false, true} {
				var calls [2]bool
				_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
					s.Blocked = func() error { return nil }
					mu := s.NewMutex("lock")
					c := mu.NewCond("ready")
					spawn := func(fn func(*schedtest.Actor)) {
						if raw {
							s.Scheduler.Go(func(a *schedtest.Actor) {
								if a.Step("start") {
									fn(a)
								}
							})
						} else {
							s.Go("", fn)
						}
					}
					for i := range 2 {
						spawn(func(a *schedtest.Actor) {
							mu.Lock(a)
							defer mu.Unlock()
							defer func() {
								if signal {
									c.Signal(a)
								} else {
									c.Broadcast()
								}
								calls[i] = true
							}()
							if holder && i == 1 {
								c.Signal(a)
								a.Step("hold")
							} else {
								c.Wait(a)
							}
						})
					}
				}, schedtest.Options{Schedule: "0,0,1,1"})
				if err != nil || calls != [2]bool{true, true} {
					t.Errorf("signal %v holder %v raw %v: %v calls, %v", signal, holder, raw, calls, err)
				}
			}
		}
	}
}

// A native wait can outlive the waiter's temporary ownership. Unlock
// takes no actor, so the runner cannot tell whose unlock comes next.
func TestCancelledWaitBlockedCleanup(t *testing.T) {
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		mu := s.NewMutex("lock")
		c := mu.NewCond("ready")
		done := make(chan struct{})
		s.Go("waiter", func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			defer func() { <-done }()
			c.Wait(a)
		})
		s.Go("holder", func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			defer close(done)
			a.Step("hold")
		})
	}, schedtest.Options{Schedule: "0,0,1,1"})
	if _, ok := errors.AsType[schedtest.Limitation](err); !ok {
		t.Fatal(err)
	}
}

func TestSignalWithoutActor(t *testing.T) {
	for n := range 3 {
		_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
			m := s.NewMutex("m")
			c := m.NewCond("c")
			for range n {
				s.Go("wait", func(a *schedtest.Actor) { m.Lock(a); defer m.Unlock(); c.Wait(a) })
			}
			s.Go("signal", func(*schedtest.Actor) { c.Signal(nil) })
		}, schedtest.Options{})
		if err == nil || !strings.Contains(err.Error(), "Signal requires its mutex") {
			t.Errorf("%d waiters: %v", n, err)
		}
	}
}

package mailbox

import (
	"errors"
	"testing"
	"time"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

func Ready(s *schedtest.Scenario) {
	r := NewResult()
	s.Go("wait", func(a *schedtest.Actor) {
		r.Wait()
		if !r.Done || !r.Seen {
			a.Fatal("wait returned without a result")
		}
	})
	s.Go("set", func(*schedtest.Actor) { r.Set() })
}

func Contended(s *schedtest.Scenario) {
	r := NewResult()
	s.Group("wait", 2, func(*schedtest.Actor) { r.Wait() })
	s.Group("set", 2, func(*schedtest.Actor) { r.Set() })
}

func Stuck(s *schedtest.Scenario) {
	r := NewResult()
	s.Go("wait", func(*schedtest.Actor) { r.Wait() })
}

func Timed(s *schedtest.Scenario) {
	r := NewResult()
	s.Go("wait", func(*schedtest.Actor) { r.Wait() })
	s.Go("retry", func(*schedtest.Actor) { time.Sleep(time.Millisecond); r.Set() })
	s.Go("last", func(*schedtest.Actor) { time.Sleep(2 * time.Millisecond); r.Set() })
}

// TestNativeResult checks both orderings against the original sync.Cond
// implementation.
func TestNativeResult(t *testing.T) {
	testNativeResult(t, schedtest.Options{})
}

func TestNativeWaitPrefix(t *testing.T) {
	testNativeResult(t, schedtest.Options{Schedule: "0"})
}

func testNativeResult(t *testing.T, opts schedtest.Options) {
	t.Helper()
	completed := 0
	stats := native.Search(t, func(r *native.Scheduler) {
		result := NewResult()
		r.Stop = func() {
			// A replay prefix can end with Wait blocked. Record the
			// actual result before releasing that waiter for cleanup.
			if result.Done && result.Seen {
				completed++
			}
			result.Set()
		}
		r.Go(func(a *schedtest.Actor) {
			if a.Step("wait") {
				result.Wait()
			}
		})
		r.Go(func(a *schedtest.Actor) {
			if a.Step("set") {
				result.Set()
			}
		})
	}, opts)
	if !stats.Replayed && (!stats.Complete || stats.Runs != 2 || completed != stats.Runs) {
		t.Fatal(stats, completed)
	}
}

// TestBothOrders runs the original methods with Set before and after Wait parks.
func TestBothOrders(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Ready)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.Search(t, schedtest.Options{Exhaustive: true}); !got.Complete || got.Runs != 6 {
			t.Fatal(got)
		}
	})
}

func TestLoneWaiter(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Stuck)
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
			got, err := m.Explore(opts)
			if deadlock, ok := errors.AsType[schedtest.Deadlock](err); !ok || deadlock != 0 || got.Steps != 2 {
				t.Fatal(got, err)
			}
		}
	})
}

// The result depends only on whether any setter has run. Neither
// waiters nor setters use the identity of their peers.
func TestWaiterSymmetry(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Contended)
		if err != nil {
			t.Fatal(err)
		}
		full := m.Search(t, schedtest.Options{})
		// A nonzero budget forces managed frames. Compare the inferred
		// group orbits with the independently sorted model threads.
		model, err := (schedtest.ModelConfig{MaxInstructions: 10000}).Compile(Contended)
		if err != nil {
			t.Fatal(err)
		}
		want := model.Search(t, schedtest.Options{Symmetry: true})
		inferred := m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
		m = m.Interchangeable(0, 2).Interchangeable(2, 2)
		reduced := m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
		undo := m.Search(t, schedtest.Options{Symmetry: true, Compact: true, Audit: true})
		if !full.Complete || full.States != 115 || !want.Complete || want.States != 47 ||
			inferred != want || reduced != want || undo != want {
			t.Fatal(full, want, inferred, reduced, undo)
		}
	})
}

// The setter deadlines start when each actor enters. The clock may
// advance again before a runnable setter gets the lock.
func TestReversibleWaits(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Timed)
		if err != nil {
			t.Fatal(err)
		}
		full := m.Search(t, schedtest.Options{})
		undo := m.Search(t, schedtest.Options{Compact: true, Audit: true})
		if !full.Complete || full.States != 142 || undo != full {
			t.Fatal(full, undo)
		}
		var script schedtest.Script
		script.Run("wait")
		script.Run("retry")
		script.Run("last")
		script.Advance(time.Millisecond)
		script.Advance(time.Millisecond)
		script.Run("last")
		script.Run("wait")
		script.Run("retry")
		script.Check(t, m)
	})
}

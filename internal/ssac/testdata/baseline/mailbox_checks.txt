package mailbox

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Ready Result.Wait Result.Set
//schedtest:scenario Contended Result.Wait*2 Result.Set*2
//schedtest:scenario Stuck Result.Wait
//schedtest:scenario Timed Result.Wait Result.Set@1ms Result.Set@2ms

// TestBothOrders checks that a waiter observes completion whether Wait or Set
// runs first.
func TestBothOrders(t *testing.T) {
	plan := newReady()
	var seen bool
	plan.Check = func(s readyState) error {
		seen = s.World.Seen && s.World.Done
		return nil
	}
	stats := plan.Replay(t, schedtest.Options{
		Trace: func(path []schedtest.Choice) {
			if !seen {
				t.Errorf("no result on %v", path)
			}
		},
	})
	if stats.Runs != 2 {
		t.Fatal(stats)
	}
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
	stats := schedtest.Search(t, func(r *schedtest.Run) {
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

// TestCopies compares copied and replayed waits and checks that a lone waiter
// deadlocks.
func TestCopies(t *testing.T) {
	compare(t, newReady())
	compare(t, newContended())
	compare(t, newTimed())
	p := newStuck()
	s := p.Resume(p.Initial, schedtest.Choice{})
	if _, n := p.Offer(s, 0); n != 0 || p.Terminal(s) == nil {
		t.Fatal(s)
	}
}

// compare matches every intermediate state on each replay path against its
// copied counterpart.
func compare[S comparable](t *testing.T, p schedtest.Plan[S]) {
	t.Helper()
	var copied, replayed [][]schedtest.Choice
	p.Test(t, schedtest.Options{Trace: func(path []schedtest.Choice) {
		copied = append(copied, path)
	}})
	var states []S
	p.Check = func(s S) error {
		states = append(states, s)
		return nil
	}
	// Trace runs inside the search, so record the first mismatch and fail
	// after Replay returns.
	var mismatch error
	p.Replay(t, schedtest.Options{Trace: func(path []schedtest.Choice) {
		replayed = append(replayed, path)
		if mismatch == nil && len(states) != len(path) {
			mismatch = fmt.Errorf("%v: %d states for %d steps", path, len(states), len(path))
		}
		s := p.Initial
		for j, c := range path {
			s = p.Resume(s, c)
			if mismatch == nil && j < len(states) && s != states[j] {
				mismatch = fmt.Errorf("after %v: got %+v, want %+v", path[:j+1], states[j], s)
			}
		}
		states = states[:0]
	}})
	if mismatch != nil {
		t.Fatal(mismatch)
	}
	if !reflect.DeepEqual(copied, replayed) {
		t.Fatal(copied, replayed)
	}
}

// TestWaiterSymmetry checks that treating identical waiters as interchangeable
// reduces the state count.
func TestWaiterSymmetry(t *testing.T) {
	m := newContended()
	full := m.Test(t, schedtest.Options{})
	reduced := m.Test(t, schedtest.Options{Symmetry: true, Verify: true})
	if reduced.States >= full.States {
		t.Fatal(full, reduced)
	}
	t.Log(full, reduced)
}

// TestReversibleWaits checks that undoing waits and timer deliveries preserves
// the search results.
func TestReversibleWaits(t *testing.T) {
	m := newContended()
	want := m.Test(t, schedtest.Options{Symmetry: true})
	if got := m.Test(t, schedtest.Options{Compact: true, Symmetry: true, Audit: true}); got != want {
		t.Fatal(got, want)
	}
	timed := newTimed()
	if got, want := timed.Test(t, schedtest.Options{Compact: true, Audit: true}), timed.Test(t, schedtest.Options{}); got != want {
		t.Fatal(got, want)
	}
}

package modeltest

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// TestMutations runs a control and one faulty variant through the same checks.
// Each fault must produce its expected counterexample.
func TestMutations(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(*schedtest.Scenario, bool)
		failure string
	}{
		{"missing signal", notification, "deadlock"},
		{"early publication", publish, "unpublished payload"},
		{"early reuse", reuse, "buffer reused"},
		{"missing CAS retry", increment, "lost update"},
		{"stale read cursor", readCursor, "missed send"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mutated := range []bool{false, true} {
				m, err := schedtest.CompileCase(mutated, tc.setup)
				if err != nil {
					t.Fatal(err)
				}
				st, err := m.Explore(schedtest.Options{})
				if !mutated {
					if err != nil || !st.Complete {
						t.Fatalf("control: %v %v", st, err)
					}
					continue
				}
				var f *schedtest.Failure
				if !errors.As(err, &f) || !strings.Contains(f.Cause.Error(), tc.failure) {
					t.Fatalf("want %q, got %v", tc.failure, err)
				}
				_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Reproducer())})
				var replay *schedtest.Failure
				if !errors.As(err, &replay) || replay.Cause.Error() != f.Cause.Error() {
					t.Fatalf("cannot replay %v: %v", f, err)
				}
			}
		})
	}
}

// notification omits the signal in the faulty variant so an earlier waiter can
// sleep forever.
func notification(s *schedtest.Scenario, broken bool) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	ready := false
	s.Go("", func(*schedtest.Actor) {
		mu.Lock()
		for !ready {
			c.Wait()
		}
		mu.Unlock()
	})
	s.Go("", func(*schedtest.Actor) {
		mu.Lock()
		ready = true
		if !broken {
			c.Signal()
		}
		mu.Unlock()
	})
}

// publish lets the faulty writer advertise readiness before storing the
// payload.
func publish(s *schedtest.Scenario, broken bool) {
	var ready atomic.Bool
	var value atomic.Int32
	s.Go("", func(*schedtest.Actor) {
		if broken {
			ready.Store(true)
		}
		value.Store(42)
		if !broken {
			ready.Store(true)
		}
	})
	s.Go("", func(*schedtest.Actor) {
		if ready.Load() && value.Load() != 42 {
			panic("unpublished payload")
		}
	})
}

// reuse lets the faulty producer overwrite a buffer before the reader
// acknowledges it.
func reuse(s *schedtest.Scenario, broken bool) {
	var value atomic.Int32
	done := make(chan struct{})
	value.Store(1)
	s.Go("", func(*schedtest.Actor) {
		if !broken {
			<-done
		}
		value.Store(2)
	})
	s.Go("", func(*schedtest.Actor) {
		if value.Load() != 1 {
			panic("buffer reused")
		}
		close(done)
	})
}

// increment drops the retry after a failed compare-and-swap in the faulty
// variant.
func increment(s *schedtest.Scenario, broken bool) {
	var n atomic.Int32
	var wg sync.WaitGroup
	wg.Add(2)
	s.Group("increment", 2, func(*schedtest.Actor) {
		defer wg.Done()
		for {
			x := n.Load()
			if n.CompareAndSwap(x, x+1) || broken {
				return
			}
		}
	})
	s.Go("", func(*schedtest.Actor) {
		wg.Wait()
		if n.Load() != 2 {
			panic("lost update")
		}
	})
}

// cursorQueue models one slot of MPSCrsMC. The producer publishes a cursor
// after filling the slot and the consumer caches it between polls.
type cursorQueue struct {
	published    atomic.Int64
	cached, read int64
	slot         int
}

// send fills the slot before publishing its cursor.
func (q *cursorQueue) send(value int) bool {
	q.slot = value
	q.published.Store(1)
	return true
}

// tryRecv refreshes the cached cursor on a miss. The faulty path reports empty
// even when the refresh finds data.
func (q *cursorQueue) tryRecv(broken bool) result {
	limit := q.cached
	if q.read >= limit {
		limit = q.published.Load()
		if broken || q.read >= limit {
			return result{}
		}
	}
	q.cached = limit
	q.read++
	return result{q.slot, true}
}

// readCursor checks that polling immediately after a successful send returns
// the published value.
func readCursor(s *schedtest.Scenario, broken bool) {
	var q cursorQueue
	s.Go("", func(*schedtest.Actor) {
		q.send(42)
		if got := q.tryRecv(broken); !got.OK || got.Value != 42 {
			panic("missed send")
		}
	})
}

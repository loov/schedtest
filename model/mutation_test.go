package model_test

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

// Run each control and its single faulty variant through the same checks.
// A mutation counts only if it produces the expected counterexample.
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
				m, err := model.CompileCase(mutated, tc.setup)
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
				path := f.Shorter
				if path == nil {
					path = f.Path
				}
				_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
				var replay *schedtest.Failure
				if !errors.As(err, &replay) || replay.Cause.Error() != f.Cause.Error() {
					t.Fatalf("cannot replay %v: %v", f, err)
				}
			}
		})
	}
}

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

// A one-slot reduction of MPSCrsMC. A producer publishes a cursor
// after filling the slot. The consumer refreshes its cached cursor
// before deciding whether a nonblocking receive can succeed.
type cursorQueue struct {
	published    atomic.Int64
	cached, read int64
	slot         int
}

func (q *cursorQueue) send(value int) bool {
	q.slot = value
	q.published.Store(1)
	return true
}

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

func readCursor(s *schedtest.Scenario, broken bool) {
	var q cursorQueue
	s.Go("", func(*schedtest.Actor) {
		q.send(42)
		if got := q.tryRecv(broken); !got.OK || got.Value != 42 {
			panic("missed send")
		}
	})
}

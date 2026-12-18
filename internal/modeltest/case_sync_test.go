package modeltest

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// syncCase holds every synchronization type the model stores in one word.
type syncCase struct {
	Mu    sync.Mutex
	RW    sync.RWMutex
	WG    sync.WaitGroup
	Once  sync.Once
	Count atomic.Int64
	Flag  atomic.Bool
	At    time.Time
	N     int
}

// TestCaseSyncFields checks that zero synchronization fields in a case input
// keep their one-word model layout so the fields after them stay aligned.
func TestCaseSyncFields(t *testing.T) {
	setup := func(s *schedtest.Scenario, c *syncCase) {
		s.Group("worker", 2, func(a *schedtest.Actor) {
			c.Once.Do(func() { c.Count.Add(1) })
			c.Mu.Lock()
			c.N++
			c.Mu.Unlock()
		})
		s.Invariant(func() bool { return c.N >= 5 && c.N <= 7 && c.Count.Load() <= 1 })
	}
	schedtest.CheckCase(t, &syncCase{N: 5}, setup, schedtest.Options{})
}

// TestCaseSyncFieldsInUse checks that a case input holding a used
// synchronization value is rejected instead of copied word by word.
func TestCaseSyncFieldsInUse(t *testing.T) {
	var c syncCase
	c.Count.Store(1)
	_, err := schedtest.CompileCase(&c, func(*schedtest.Scenario, *syncCase) {})
	if err == nil || !strings.Contains(err.Error(), "sync/atomic.Int64") {
		t.Fatal(err)
	}
}

// Package basic checks a counter without changing its implementation.
package basic

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// Counter counts completed increments.
type Counter struct {
	mu sync.Mutex
	n  int
}

// Add holds the lock across both the read and the write.
func (c *Counter) Add() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
}

// TestCounter checks that every completed call contributes one increment.
func TestCounter(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var c Counter
		done := 0
		s.Group("add", 2, func(*schedtest.Actor) {
			c.Add()
			done++
		})
		s.Invariant(func() bool { return c.n == done })
	}
	schedtest.RunTest(t, func(t *testing.T) {
		schedtest.Check(t, setup, schedtest.Options{})
	})
}

package schedtest_test

import (
	"errors"
	"fmt"
	"sync"

	"github.com/loov/schedtest"
)

// ExampleCheck explores both orders in which two callers can claim a job.
// In a test, schedtest.Check(t, claim, schedtest.Options{}) runs the same
// search and fails t on the first error. Compile and Explore do it without
// a testing handle.
func ExampleCheck() {
	claim := func(s *schedtest.Scenario) {
		var once sync.Once
		claims := 0
		s.Group("claim", 2, func(*schedtest.Actor) {
			once.Do(func() { claims++ })
		})
		s.Invariant(func() bool { return claims <= 1 })
	}
	m, err := schedtest.Compile(claim)
	if err != nil {
		fmt.Println(err)
		return
	}
	stats, err := m.Explore(schedtest.Options{})
	fmt.Println(stats.Complete, err)
	// Output: true <nil>
}

// splitCounter allows an intervening update between the locked read and write.
type splitCounter struct {
	mu sync.Mutex
	n  int
}

// Add reads and writes under separate locks, so two calls can both read
// the old count.
func (c *splitCounter) Add() {
	c.mu.Lock()
	n := c.n
	c.mu.Unlock()

	c.mu.Lock()
	c.n = n + 1
	c.mu.Unlock()
}

// ExampleCompile shows how to compile a scenario once and inspect the failure
// returned by Explore.
func ExampleCompile() {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var c splitCounter
		done := 0
		s.Group("add", 2, func(*schedtest.Actor) {
			c.Add()
			done++
		})
		s.Invariant(func() bool { return c.n == done })
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	_, err = m.Explore(schedtest.Options{})
	var failure *schedtest.Failure
	if errors.As(err, &failure) {
		fmt.Println("replay:", schedtest.Schedule(failure.Reproducer()))
	}
	// Output:
	// replay: 0,0,1,1,1,0
}

// ExampleLinearize finds a sequential order for two overlapping increments.
// The later call returns first with a total of one.
func ExampleLinearize() {
	// addSequential is the specification: from a total, Add(delta) leads
	// to total+delta and returns it.
	addSequential := func(total, delta int64) (next, result int64) {
		return total + delta, total + delta
	}
	history := []schedtest.Operation[int64, int64]{
		{Start: 1, End: 4, Input: 1, Output: 2}, // Add(1) returned 2
		{Start: 2, End: 3, Input: 1, Output: 1}, // Add(1) returned 1
	}
	order, err := schedtest.Linearize(int64(0), history, addSequential)
	fmt.Println(order, err)
	// Output:
	// [1 0] <nil>
}

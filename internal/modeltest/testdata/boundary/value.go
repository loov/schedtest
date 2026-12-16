package boundary

import "sync/atomic"

// Value holds the atomic counter used to test calls across package boundaries.
type Value struct{ n atomic.Int32 }

// Add returns the counter after adding x atomically.
func (v *Value) Add(x int32) int32 { return v.n.Add(x) }

// Read loads the counter without changing it.
func (v *Value) Read() int32 { return v.n.Load() }

var ready = make(chan struct{})
var limit = 17

// init closes the channel during package initialization so the model must
// reproduce its closed state.
func init() { close(ready) }

// Ready returns the channel closed by package initialization.
func Ready() <-chan struct{} { return ready }

// Limit exposes a package variable initialized outside the scenario.
func Limit() int { return limit }

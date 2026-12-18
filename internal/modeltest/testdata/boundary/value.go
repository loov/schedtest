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

// Scale starts at 3. An importing package may replace it in its own
// initializer.
var Scale = 3

func one() int { return 1 }

// The hooks below start as one. An importing package replaces each during
// its own initialization, directly or from a generic function.
var direct, generic = one, one

// SetDirect replaces the direct hook.
func SetDirect(f func() int) { direct = f }

// SetGeneric replaces the generic hook.
func SetGeneric(f func() int) { generic = f }

// Direct calls the direct hook.
func Direct() int { return direct() }

// Generic calls the generic hook.
func Generic() int { return generic() }

// Package schedtest finds concurrency bugs by trying different orders
// in which goroutines can run. When a test fails, it prints a schedule
// you can replay with go test.
//
// Call [Run] once in a top-level test. Inside its callback, use [Check]
// with an empty [Options] value. Create shared state in the [Scenario]
// setup function. Register one caller with [Scenario.Go] or several with
// [Scenario.Group]. Each caller is an actor. Use [Scenario.Invariant]
// to say what must hold after each step.
//
// Run builds a test binary with compiled scenarios. Actors can switch at
// operations such as locking a mutex or receiving from a channel. Use
// [Compile] inside the callback to explore one machine several times.
// For benchmarks, put setup and the measured loop inside [RunBenchmark].
//
// Use [CheckCase] to vary inputs. Use [Test] to run real goroutines
// and mark scheduling points with [Actor.Step] and [Actor.Choose].
// Go decides the order of goroutines that wake together inside a step.
//
// Keep setup and choices deterministic so failures replay. See the
// [guides and examples] for a walkthrough and the supported Go subset.
//
// [guides and examples]: https://github.com/loov/schedtest/tree/main/docs
package schedtest

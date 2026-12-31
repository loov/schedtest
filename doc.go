// Package schedtest finds concurrency bugs by trying different orders
// in which goroutines can run. When a test fails, it prints a schedule
// you can replay with go test.
//
// Call [Run] once in a top-level test. Inside its callback, use [Check]
// with an empty [Options] value to search a [Scenario].
//
//	func TestClaim(t *testing.T) {
//		schedtest.Run(t, func(t *testing.T) {
//			schedtest.Check(t, func(s *schedtest.Scenario) {
//				var once sync.Once
//				claims := 0
//				s.Group("claim", 2, func(*schedtest.Actor) {
//					once.Do(func() { claims++ })
//				})
//				s.Invariant(func() bool { return claims <= 1 })
//			}, schedtest.Options{})
//		})
//	}
//
// Each caller is an actor. Here Scenario.Group registers two callers
// that share one sync.Once. Scenario.Invariant checks after each step
// that at most one caller has claimed the job.
//
// Run builds a test binary with compiled scenarios. Actors can switch at
// operations such as locking a mutex or receiving from a channel. Use
// [Compile] inside the callback to explore one machine several times.
// For benchmarks, put setup and the measured loop inside [RunBenchmark].
//
// Use [CheckCases] to try a table of inputs. Use [native.Check] to run real goroutines
// and mark scheduling points with Actor.Step and Actor.Choose.
// Go decides the order of goroutines that wake together inside a step.
//
// Use [machine.Machine] to supply your own state and transitions.
// Keep setup and choices deterministic so failures replay. See the
// [guides and examples] for a walkthrough and the supported Go subset.
//
// [native.Check]: https://pkg.go.dev/github.com/loov/schedtest/native#Check
// [machine.Machine]: https://pkg.go.dev/github.com/loov/schedtest/machine#Machine
// [guides and examples]: https://github.com/loov/schedtest/tree/main/docs
package schedtest

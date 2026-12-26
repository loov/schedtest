package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func twice(yield func() bool) { yield(); yield() }

func swallow(yield func() bool) {
	defer func() { recover() }()
	yield()
}

func TestRangeProtocolPanics(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("iterator", func(a *schedtest.Actor) {
			const prefix = "runtime runtime error: range function "
			panicProgram(a, prefix+"continued iteration after function for loop body returned false", func() {
				for range twice {
					break
				}
			})
			panicProgram(a, prefix+"recovered a loop body panic and did not resume panicking", func() {
				for range swallow {
					panic("lost")
				}
			})
			panicProgram(a, prefix+"continued iteration after loop body panic", func() {
				for range func(yield func() bool) { swallow(yield); yield() } {
					panic("lost")
				}
			})
			for _, stop := range []bool{false, true} {
				var saved func() bool
				for range func(yield func() bool) { saved = yield; yield() } {
					if stop {
						break
					}
				}
				a.Step("exited")
				panicProgram(a, prefix+"continued iteration after whole loop exit", func() { saved() })
			}
			var previous func() bool
			for range 2 {
				for range func(yield func() bool) {
					if previous != nil {
						panicProgram(a, prefix+"continued iteration after whole loop exit", func() { previous() })
					}
					previous = yield
					yield()
				} {
					break
				}
			}
			panicProgram(a, "yield function called after range loop exit", func() {
				for range twice {
					panic("yield function called after range loop exit")
				}
			})
		})
	})
}

func callYield(yield func() bool) { yield() }

func recoverInLoop(mode int) string {
	x := catchPanic(func() {
		defer func() {
			switch mode {
			case 0:
				for range callYield {
					recover()
				}
			case 1:
				for range func(yield func() bool) { callYield(yield) } {
					for range callYield {
						recover()
					}
				}
			case 2:
				for range callYield {
					func() { recover() }()
				}
			case 3:
				for range func(yield func() bool) { defer yield(); panic("inner") } {
					recover()
				}
			}
		}()
		panic("outer")
	})
	if x == nil {
		return ""
	}
	return x.(string)
}

// Go 1.28 lets a direct recover in the loop body reach the panic that
// deferred the enclosing function. Compare with the running toolchain.
func TestRangeRecover(t *testing.T) {
	type result struct {
		Mode int
		Want string
	}
	for i := range 4 {
		want := recoverInLoop(i)
		m, err := schedtest.CompileCase(result{i, want}, func(s *schedtest.Scenario, r result) {
			s.Go("recover", func(a *schedtest.Actor) {
				got := recoverInLoop(r.Mode)
				if got != r.Want {
					a.Fatalf("mode %d: want %q, got %q", r.Mode, r.Want, got)
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); err != nil {
			t.Error(err)
		}
	}
}

func TestRangeExitAfterPanic(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("iterator", func(a *schedtest.Actor) {
			var saved func() bool
			iter := func(yield func() bool) { saved = yield; yield(); panic("iterator") }
			for _, ret := range []bool{false, true} {
				catchPanic(func() {
					for range iter {
						if ret {
							return
						}
						break
					}
				})
				a.Step("after recovery")
				panicProgram(a, "runtime runtime error: range function continued iteration after function for loop body returned false", func() { saved() })
			}
		})
	})
}

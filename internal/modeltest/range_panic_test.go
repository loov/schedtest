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

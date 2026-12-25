package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func makeOne[T any](n int) []T { return make([]T, n, 1) }

func TestMakeSliceConstantCap(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("make", func(a *schedtest.Actor) {
			n := a.Choose("n", 1) + 1
			if len(makeOne[int](n)) != 1 {
				a.Fatal("valid length")
			}
			const badLen = "runtime runtime error: makeslice: len out of range"
			const badCap = "runtime runtime error: makeslice: cap out of range"
			panicProgram(a, badLen, func() { _ = makeOne[int](-n) })
			panicProgram(a, badCap, func() { _ = make([]int, n+1, 1) })
			panicProgram(a, badLen, func() { _ = make([]int, -n, n) })
			panicProgram(a, badCap, func() { _ = make([]int, n+1, n) })
			panicProgram(a, "runtime runtime error: slice bounds out of range [:2] with length 1", func() {
				_ = new([1]int)[:n+1]
			})
		})
	})
}

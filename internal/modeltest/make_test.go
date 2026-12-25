package modeltest

import (
	"math"
	"testing"
	"unsafe"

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

func TestMakeSliceOverflow(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("make", func(a *schedtest.Actor) {
			n := int64(math.MaxInt) - int64(a.Choose("delta", 1))
			if z := make([]struct{}, n); int64(len(z)) != n || int64(cap(z)) != n {
				a.Fatal("lost representable length")
			}
			const badLen = "runtime runtime error: makeslice: len out of range"
			const badCap = "runtime runtime error: makeslice: cap out of range"
			panicProgram(a, badLen, func() { _ = make([]struct{}, n+1) })
			panicProgram(a, badCap, func() { _ = make([]struct{}, 0, n+1) })
			panicProgram(a, badLen, func() { _ = make([]int, n) })
			panicProgram(a, badCap, func() { _ = make([]int, 0, n) })
		})
	})
}

func TestMakeChannelOverflow(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("make", func(a *schedtest.Actor) {
			n := int64(math.MaxInt) - int64(a.Choose("delta", 1))
			const badCap = "runtime makechan: size out of range"
			panicProgram(a, badCap, func() { _ = make(chan struct{}, n+1) })
			panicProgram(a, badCap, func() { _ = make(chan int, n) })
		})
	})
}

func TestUnsafeSliceOverflow(t *testing.T) {
	// The native checkptr instrumentation can turn this deliberate
	// overflow into a fatal error under -race.
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("slice", func(a *schedtest.Actor) {
			n := int64(math.MaxInt) - int64(a.Choose("delta", 1))
			const badLen = "runtime runtime error: unsafe.Slice: len out of range"
			p := unsafe.SliceData(make([]int, 1))
			panicProgram(a, badLen, func() { _ = unsafe.Slice(p, n) })
			panicProgram(a, badLen, func() { _ = unsafe.Slice((*byte)(nil), n+1) })
		})
	}, schedtest.Options{})
}

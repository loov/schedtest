package modeltest

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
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
			// The product fits in uintptr, but no Go pointer leaves that many bytes.
			q := unsafe.SliceData(make([]uint16, 1))
			panicProgram(a, badLen, func() { _ = unsafe.Slice(q, n-2047) })
			panicProgram(a, badLen, func() { _ = unsafe.Slice(q, n) })
			if len(unsafe.Slice(q, 1)) != 1 {
				a.Fatal("valid length")
			}
			panicProgram(a, badLen, func() { _ = unsafe.Slice((*byte)(nil), n+1) })
		})
	}, schedtest.Options{})
}

// Keep the allocation on the heap so the compiler calls runtime.makeslice.
//
//go:noinline
func heapBytes(n, c int) []byte { return make([]byte, n, c) }

func TestMakeRuntimeLimit(t *testing.T) {
	if unsafe.Sizeof(int(0)) < 8 {
		t.Skip("MaxInt bytes fit in a 32-bit allocation size")
	}
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("make", func(a *schedtest.Actor) {
			n := math.MaxInt - a.Choose("delta", 1)
			c := 1024 + a.Choose("cap", 1)
			const badLen = "runtime runtime error: makeslice: len out of range"
			const badCap = "runtime runtime error: makeslice: cap out of range"
			panicProgram(a, badLen, func() { _ = heapBytes(n, c) })
			panicProgram(a, badLen, func() { _ = make([]byte, n) })
			panicProgram(a, badCap, func() { _ = heapBytes(0, n) })
			panicProgram(a, "runtime makechan: size out of range", func() { _ = make(chan byte, n) })
		})
	})
}

func TestGrowRuntimeLimit(t *testing.T) {
	if unsafe.Sizeof(int(0)) < 8 {
		t.Skip("MaxInt bytes fit in a 32-bit allocation size")
	}
	// Instrumented builds may panic in the temporary make before append.
	n := math.MaxInt
	want := [2]string{
		recoveredText(func() { _ = slices.Grow([]byte{1}, n) }),
		recoveredText(func() { _ = slices.Grow([]int(nil), n) }),
	}
	schedtest.CheckCase(t, want, func(s *schedtest.Scenario, want [2]string) {
		s.Go("grow", func(a *schedtest.Actor) {
			n := math.MaxInt - a.Choose("delta", 1)
			panicProgram(a, want[0], func() { _ = slices.Grow([]byte{1}, n) })
			panicProgram(a, want[1], func() { _ = slices.Grow([]int(nil), n) })
			const bad = "runtime runtime error: growslice: len out of range"
			panicProgram(a, bad, func() { _ = slices.Grow([]struct{}{{}}, n) })
			if cap(slices.Grow([]struct{}(nil), n)) != n {
				a.Fatal("lost representable growth")
			}
		})
	}, schedtest.Options{})
}

func TestGrowModelLimit(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("grow", func(*schedtest.Actor) {
			_ = slices.Grow([]byte(nil), 1<<21)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); !errors.As(err, new(schedtest.Limitation)) {
		t.Fatal(err)
	}
}

func TestAppendMakeOverflow(t *testing.T) {
	if unsafe.Sizeof(int(0)) < 8 {
		t.Skip("MaxInt bytes fit in a 32-bit allocation size")
	}
	n := math.MaxInt
	want := recoveredText(func() { _ = append([]int{1}, make([]int, n)...) })
	schedtest.CheckCase(t, want, func(s *schedtest.Scenario, want string) {
		s.Go("grow", func(a *schedtest.Actor) {
			n := math.MaxInt - a.Choose("delta", 1)
			type list []int
			panicProgram(a, want, func() { _ = append(list{1}, (make(list, n))...) })
			const bad = "runtime runtime error: makeslice: len out of range"
			panicProgram(a, bad, func() { _ = append(list{1}, make(list, n, n)...) })
			panicProgram(a, bad, func() { tmp := make(list, n); _ = append(list{1}, tmp...) })
			panicProgram(a, bad, func() { _ = append(list{1}, make(list, -n)...) })
		})
	}, schedtest.Options{})
}

func TestBuilderGrowOverflow(t *testing.T) {
	if unsafe.Sizeof(int(0)) < 8 {
		t.Skip("MaxInt bytes fit in a 32-bit allocation size")
	}
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("grow", func(a *schedtest.Actor) {
			var b strings.Builder
			n := math.MaxInt - a.Choose("delta", 1)
			panicProgram(a, "runtime runtime error: makeslice: len out of range", func() { b.Grow(n) })
			b.WriteString("text")
			b.Grow(12)
			if b.String() != "text" || b.Cap() < 16 {
				a.Fatal("lost content or capacity")
			}
		})
	})
}

func makeGenericCapacity[T ~uint64](a *schedtest.Actor) {
	const huge = uint64(1) << 63
	panicProgram(a, "runtime runtime error: makeslice: cap out of range", func() {
		_ = make([]byte, 0, +(T(huge)))
	})
	panicProgram(a, "runtime runtime error: makeslice: len out of range", func() {
		_ = make([]byte, T(huge))
	})
	for range 2 {
		if cap(make([]byte, 0, T(5))) != 5 || len(make([]byte, T(3))) != 3 {
			a.Fatal("valid size")
		}
	}
}

func TestMakeGenericCapacity(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("make", func(a *schedtest.Actor) {
			type size uint64
			makeGenericCapacity[size](a)
		})
	}
	schedtest.Both(t, setup)
	schedtest.ModelConfig{SharedMemory: true}.Check(t, setup, schedtest.Options{Verify: true})
}

//go:noinline
func appendWide(n int64) []int { return append([]int{1}, make([]int, n)...) }

func TestAppendMakeWide(t *testing.T) {
	// On 386 a nonconstant int64 length precludes append fusion.
	want := recoveredText(func() { _ = appendWide(math.MaxInt) })
	schedtest.CheckCase(t, want, func(s *schedtest.Scenario, want string) {
		s.Go("grow", func(a *schedtest.Actor) {
			n := int64(math.MaxInt - a.Choose("delta", 1))
			panicProgram(a, want, func() { _ = appendWide(n) })
			if len(appendWide(2)) != 3 {
				a.Fatal("valid append")
			}
		})
	}, schedtest.Options{})
}

func TestAppendMakeBoundary(t *testing.T) {
	if unsafe.Sizeof(int(0)) < 8 || gosource.Instrumented() {
		t.Skip("requires a 64-bit build with append fusion")
	}
	// The requested length alone fits runtime.maxAlloc, but adding
	// the initial byte does not. Never allocate this slice natively.
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("grow", func(a *schedtest.Actor) {
			n := int64(1)<<48 - int64(a.Choose("delta", 1))
			panicProgram(a, "runtime runtime error: growslice: len out of range", func() {
				_ = append([]byte{1}, make([]byte, n)...)
			})
		})
	}, schedtest.Options{})
}

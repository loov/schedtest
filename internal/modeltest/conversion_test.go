package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func constantRune[T ~string | ~int32]() T { return T('β') }

func constantText[T ~string](out *T) {
	*out = T('A')
	if T(rune(0)) != "\x00" || T(rune(-1)) != "�" || T(rune(0xd800)) != "�" || T(rune(0x110000)) != "�" {
		panic("wrong code point")
	}
}

func checkConstantText() {
	type text string
	type alias = text
	var s alias
	constantText(&s)
	if s != "A" || constantRune[text]() != "β" || constantRune[rune]() != 'β' {
		panic("wrong rune conversion")
	}
}

func TestConstantText(t *testing.T) {
	checkConstantText()
	for _, shared := range []bool{false, true} {
		schedtest.ModelConfig{Interpret: useInterpreter, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
			s.Go("convert", func(*schedtest.Actor) { checkConstantText() })
		}, schedtest.Options{})
	}
}

func constantReal[T ~float32 | ~float64]() T { return T(3.5 + 0i) }

func TestConstantReal(t *testing.T) {
	type ratio float32
	for _, shared := range []bool{false, true} {
		schedtest.ModelConfig{Interpret: useInterpreter, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
			s.Go("convert", func(*schedtest.Actor) {
				if constantReal[ratio]() != 3.5 || constantReal[float64]() != 3.5 {
					panic("wrong real value")
				}
			})
		}, schedtest.Options{})
	}
}

func constantInt[T ~int | ~uint64]() T {
	var n T
	for i := T(0.0); i < T(3+0i); i++ {
		n += T(3.0)
	}
	return n
}

func TestIntegralConstants(t *testing.T) {
	for _, shared := range []bool{false, true} {
		schedtest.ModelConfig{Interpret: useInterpreter, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
			s.Go("convert", func(*schedtest.Actor) {
				x := constantInt[int]()
				if x != 9 || constantInt[uint64]() != 9 || x<<3.0 != 72 || x>>(3+0i) != 1 {
					panic("wrong integer constant or shift")
				}
			})
		}, schedtest.Options{})
	}
}

func sumConstantLane[T ~int](slots []int) (n int) {
	for i := T(0.0); i < T(len(slots)); i++ {
		n += slots[i]
	}
	return n
}

func TestIntegralLaneCounter(t *testing.T) {
	schedtest.ModelConfig{Interpret: useInterpreter}.Check(t, func(s *schedtest.Scenario) {
		laneIndexUse(s, func(_ worker, slots []int) bool { return sumConstantLane[int](slots) != 0 })
	}, schedtest.Options{Verify: true, Symmetry: true})
}

func narrowConstant[T ~int](out *uint8) {
	*out = uint8(T(300))
	if int8(T(255)) != -1 || int16(int8(T(255))) != -1 || uint64(T(-1)) != ^uint64(0) {
		panic("wrong signed conversion")
	}
}

func freshConstantSlice[T ~[]byte]() {
	for range 2 {
		b := []byte(T("x"))
		if b[0] != 'x' {
			panic("reused a slice from an earlier conversion")
		}
		b[0] = 'y'
	}
}

func TestNarrowConstant(t *testing.T) {
	for _, shared := range []bool{false, true} {
		schedtest.ModelConfig{Interpret: useInterpreter, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
			s.Go("convert", func(*schedtest.Actor) {
				var out uint8
				narrowConstant[int](&out)
				freshConstantSlice[[]byte]()
				if out != 44 {
					panic("wrong unsigned conversion")
				}
			})
		}, schedtest.Options{})
	}
}

type constantBox[T ~float32 | ~float64] struct{}

func (constantBox[T]) round() float64 {
	return func() float64 {
		type value = T
		return float64(+(value(16777217)))
	}()
}

func roundComplex[T ~complex64]() complex128 {
	return complex128(T(16777217 + 16777217i))
}

func TestRoundedConstant(t *testing.T) {
	for _, shared := range []bool{false, true} {
		schedtest.ModelConfig{Interpret: useInterpreter, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
			s.Go("convert", func(*schedtest.Actor) {
				type ratio float32
				if (constantBox[ratio]{}).round() != 16777216 || (constantBox[float64]{}).round() != 16777217 {
					panic("wrong floating-point rounding")
				}
				if roundComplex[complex64]() != 16777216+16777216i {
					panic("wrong complex rounding")
				}
			})
		}, schedtest.Options{})
	}
}

func truncateConstant[T ~float32 | ~float64]() int {
	for range 2 {
		if int(T(3.75)) != 3 || int(T(-3.75)) != -3 {
			panic("wrong float truncation")
		}
	}
	return int(T(16777217))
}

func TestTruncatedConstant(t *testing.T) {
	for _, shared := range []bool{false, true} {
		schedtest.ModelConfig{Interpret: useInterpreter, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
			s.Go("convert", func(*schedtest.Actor) {
				if truncateConstant[float32]() != 16777216 || truncateConstant[float64]() != 16777217 {
					panic("wrong float to int rounding")
				}
			})
		}, schedtest.Options{})
	}
}

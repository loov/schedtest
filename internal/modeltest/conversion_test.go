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
		schedtest.ModelConfig{Interpret: true, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
			s.Go("convert", func(*schedtest.Actor) { checkConstantText() })
		}, schedtest.Options{})
	}
}

func constantReal[T ~float32 | ~float64]() T { return T(3.5 + 0i) }

func TestConstantReal(t *testing.T) {
	type ratio float32
	for _, shared := range []bool{false, true} {
		schedtest.ModelConfig{Interpret: true, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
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
		schedtest.ModelConfig{Interpret: true, SharedMemory: shared}.Check(t, func(s *schedtest.Scenario) {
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
	schedtest.ModelConfig{Interpret: true}.Check(t, func(s *schedtest.Scenario) {
		laneIndexUse(s, func(_ worker, slots []int) bool { return sumConstantLane[int](slots) != 0 })
	}, schedtest.Options{Verify: true, Symmetry: true})
}

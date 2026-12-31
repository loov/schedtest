package variants

import (
	"math/bits"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func rotate[T ~uint32](x T) uint32 {
	return bits.RotateLeft32(uint32(x), -1)
}

func split(x uint32) uint32 {
	sum, carry := bits.Add32(x, 1, 0)
	return sum ^ carry
}

func wordOps(s *schedtest.Scenario) {
	var seen uint
	s.Go("word", func(a *schedtest.Actor) {
		x := uint32(a.Choose("high", 2))
		var wrong uint32
		for range 2 {
			sum, carry := bits.Add32(^x, 1, 0)
			wrong |= sum ^ carry ^ split(^x)
			a.Step("split")
			diff, borrow := bits.Sub32(sum, 1, 0)
			wrong |= diff ^ ^x
			wrong |= carry ^ borrow
			wrong |= rotate(carry) ^ ((1 - x) << 31)
		}
		if wrong != 0 {
			panic("word arithmetic")
		}
		hi, lo := bits.Mul(^uint(0), 2)
		seen = bits.Reverse(hi)
		if bits.TrailingZeros(seen) != bits.UintSize-1 || lo != ^uint(1) {
			panic("word width")
		}
	})
}

func divide(s *schedtest.Scenario) {
	s.Go("divide", func(a *schedtest.Actor) {
		_, _ = bits.Div64(1, 1, uint64(a.Choose("divisor", 2)))
	})
}

func TestWords(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, shared := range []bool{false, true} {
			cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, SharedMemory: shared}
			got := cfg.Check(t, wordOps, schedtest.Options{})
			if got.Runs != 2 || !got.Complete {
				t.Fatal(shared, got)
			}
		}
		m, err := schedtest.Compile(divide)
		if err != nil {
			t.Fatal(err)
		}
		for schedule, want := range map[string]string{"0,0": "integer divide by zero", "0,0.1": "integer overflow"} {
			if _, err := m.Explore(schedtest.Options{Schedule: schedule}); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatal(schedule, err)
			}
		}
	})
}

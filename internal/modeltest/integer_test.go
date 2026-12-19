package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestNarrowIntegers checks that arithmetic on integer kinds narrower
// than a word wraps the way Go's does.
func TestNarrowIntegers(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var u8, i8 = uint8(250), int8(120)
			var u16, i32 = uint16(0xfff0), int32(-2147483600)
			var u64 = uint64(1) << 63
			d := 10
			for range 2 {
				u8 += uint8(d)
				i8 += int8(d)
				u16 = u16*2 | 1
				i32 -= int32(d) * 10
				u64 = u64&^1 ^ 3
			}
			if u8 != 14 || i8 != -116 || u16 != 0xffc3 || i32 != 2147483496 || u64 != 1<<63|1 {
				panic("wrong wrap")
			}
		})
	}, schedtest.Options{})
}

package linear

import (
	"math"
	"testing"
)

func TestSameConfig(t *testing.T) {
	nan := math.NaN()
	other := math.Float64frombits(math.Float64bits(nan) + 1)
	type key struct{ x [1]complex128 }
	pair := func(r, i float64) any { return key{[1]complex128{complex(r, i)}} }
	for _, tc := range []struct {
		a, b any
		want bool
	}{
		{nil, nil, true}, {nil, nan, false}, {nan, nan, true}, {nan, other, false},
		{pair(nan, 0), pair(nan, 0), true},
		{pair(nan, 0), pair(nan, math.Copysign(0, -1)), false},
		{pair(nan, 0), pair(other, 0), false},
		{float32(nan), float32(nan), true}, {float32(nan), nan, false},
		{[]int{}, []int{}, false},
	} {
		if got := sameConfig(tc.a, tc.b); got != tc.want {
			t.Errorf("%v and %v: got %t", tc.a, tc.b, got)
		}
	}
}

func TestSameConfigNarrowNaN(t *testing.T) {
	s := math.Float32frombits(0x7f800001)
	q := math.Float32frombits(0x7fc00001)
	type scalar float32
	type pair complex64
	type config struct{ key any }
	for _, tc := range []struct{ a, b any }{
		{s, q},
		{scalar(s), scalar(q)},
		{complex(s, q), complex(q, q)},
		{pair(complex(q, s)), pair(complex(q, q))},
		{config{[1]scalar{scalar(s)}}, config{[1]scalar{scalar(q)}}},
		{[1]struct{ value pair }{{pair(complex(s, q))}}, [1]struct{ value pair }{{pair(complex(q, q))}}},
	} {
		if sameConfig(tc.a, tc.b) || !sameConfig(tc.a, tc.a) {
			t.Errorf("%T: lost NaN bits", tc.a)
		}
	}
}

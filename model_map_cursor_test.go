package schedtest

import (
	"go/types"
	"math"
	"testing"
)

func TestNaNCursor(t *testing.T) {
	nan := int64(math.Float64bits(math.NaN()))
	typ := types.Typ[types.Float64]
	v := Executor{image: &image{program: &program{}, size: 2, flat: make([]int64, 2)}}
	data := []int64{0, 7, nan, 1, nan, 2, nan, 3}
	if got := v.nextNaN(1, 0, typ, data); got != 1 || v.nan.next != 4 {
		t.Fatal(got, v.nan)
	}
	if got := v.nextNaN(1, 1, typ, data); got != 2 || v.nan.next != 6 {
		t.Fatal(got, v.nan)
	}
	v.mapWrite(1, 0, mapAll(1))
	copy(data, data[2:])
	data = data[:6]
	if got := v.nextNaN(1, 2, typ, data); got != 3 {
		t.Fatal(got)
	}
	if got := v.nextNaN(2, 0, typ, data); got != 1 {
		t.Fatal(got)
	}
}

func BenchmarkNaNRange(b *testing.B) {
	v := Executor{image: &image{program: &program{}}}
	data := make([]int64, 2048)
	for i := range 1024 {
		data[2*i] = int64(math.Float64bits(math.NaN()))
	}
	for b.Loop() {
		for n := range int64(1024) {
			v.nextNaN(1, n, types.Typ[types.Float64], data)
		}
	}
}

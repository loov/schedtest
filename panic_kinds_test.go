package schedtest

import (
	"errors"
	"reflect"
	"testing"
	"unsafe"
)

// TestCompareKinds has rows for each reflect.Kind. A value that two runs
// allocate separately must never count as a definite mismatch.
func TestCompareKinds(t *testing.T) {
	const (
		equal = iota
		different
		unclear // the values differ only in their identity
	)
	type named chan int
	a, b, zero := 1, 1, 0
	f, g := func() {}, func() {}
	c, d := make(chan int), make(chan int)
	full := make(chan int, 2)
	full <- 1
	pa, pb := unsafe.Pointer(&a), unsafe.Pointer(&b)
	pair := [2]int{}
	seen := make(map[reflect.Kind]bool)
	for _, tc := range []struct {
		kind reflect.Kind
		name string
		x, y any
		want int
	}{
		{reflect.Bool, "equal", true, true, equal},
		{reflect.Bool, "value", true, false, different},
		{reflect.Int, "equal", 1, 1, equal},
		{reflect.Int, "value", 1, 2, different},
		{reflect.Int8, "equal", int8(1), int8(1), equal},
		{reflect.Int8, "value", int8(1), int8(2), different},
		{reflect.Int16, "equal", int16(1), int16(1), equal},
		{reflect.Int16, "value", int16(1), int16(2), different},
		{reflect.Int32, "equal", int32(1), int32(1), equal},
		{reflect.Int32, "value", int32(1), int32(2), different},
		{reflect.Int64, "equal", int64(1), int64(1), equal},
		{reflect.Int64, "value", int64(1), int64(2), different},
		{reflect.Uint, "equal", uint(1), uint(1), equal},
		{reflect.Uint, "value", uint(1), uint(2), different},
		{reflect.Uint8, "equal", uint8(1), uint8(1), equal},
		{reflect.Uint8, "value", uint8(1), uint8(2), different},
		{reflect.Uint16, "equal", uint16(1), uint16(1), equal},
		{reflect.Uint16, "value", uint16(1), uint16(2), different},
		{reflect.Uint32, "equal", uint32(1), uint32(1), equal},
		{reflect.Uint32, "value", uint32(1), uint32(2), different},
		{reflect.Uint64, "equal", uint64(1), uint64(1), equal},
		{reflect.Uint64, "value", uint64(1), uint64(2), different},
		{reflect.Uintptr, "equal", uintptr(1), uintptr(1), equal},
		{reflect.Uintptr, "value", uintptr(1), uintptr(2), different},
		{reflect.Float32, "equal", float32(1), float32(1), equal},
		{reflect.Float32, "value", float32(1), float32(2), different},
		{reflect.Float64, "equal", 1.0, 1.0, equal},
		{reflect.Float64, "value", 1.0, 2.0, different},
		{reflect.Complex64, "equal", complex64(1), complex64(1), equal},
		{reflect.Complex64, "value", complex64(1), complex64(2), different},
		{reflect.Complex128, "equal", complex128(1), complex128(1), equal},
		{reflect.Complex128, "value", complex128(1), complex128(2), different},
		{reflect.String, "equal", "a", "a", equal},
		{reflect.String, "value", "a", "b", different},

		{reflect.Array, "equal", [1]chan int{c}, [1]chan int{c}, equal},
		{reflect.Array, "value", [2]any{c, 1}, [2]any{d, 2}, different},
		{reflect.Array, "identity", [1]chan int{c}, [1]chan int{d}, unclear},
		{reflect.Slice, "equal", []int{1}, []int{1}, equal},
		{reflect.Slice, "value", []any{c, 1}, []any{d, 2}, different},
		{reflect.Slice, "identity", []chan int{c}, []chan int{d}, unclear},
		{reflect.Struct, "equal", struct{ C chan int }{c}, struct{ C chan int }{c}, equal},
		{reflect.Struct, "value", struct {
			C chan int
			N int
		}{c, 1}, struct {
			C chan int
			N int
		}{d, 2}, different},
		{reflect.Struct, "identity", struct{ C chan int }{c}, struct{ C chan int }{d}, unclear},
		{reflect.Interface, "equal", [1]any{c}, [1]any{c}, equal},
		{reflect.Interface, "type", [1]any{c}, [1]any{named(c)}, different},
		{reflect.Interface, "nil", [1]any{c}, [1]any{nil}, different},
		{reflect.Interface, "identity", [1]any{c}, [1]any{d}, unclear},
		{reflect.Pointer, "equal", &a, &b, equal},
		{reflect.Pointer, "value", &a, &zero, different},
		{reflect.Pointer, "identity", &c, &d, unclear},
		{reflect.Map, "equal", map[int]int{1: 1}, map[int]int{1: 1}, equal},
		{reflect.Map, "value", map[int]any{1: c, 2: 1}, map[int]any{1: d, 2: 2}, different},
		{reflect.Map, "identity", map[int]chan int{1: c}, map[int]chan int{1: d}, unclear},
		{reflect.Func, "nil", (func())(nil), (func())(nil), equal},
		{reflect.Func, "one nil", f, (func())(nil), different},
		{reflect.Func, "identity", f, g, unclear},

		{reflect.Chan, "equal", c, c, equal},
		{reflect.Chan, "nil", (chan int)(nil), (chan int)(nil), equal},
		{reflect.Chan, "one nil", c, (chan int)(nil), different},
		{reflect.Chan, "type", make(chan int), make(chan int8), different},
		{reflect.Chan, "direction", (<-chan int)(c), (chan<- int)(c), different},
		{reflect.Chan, "capacity", make(chan int), make(chan int, 2), different},
		{reflect.Chan, "length", make(chan int, 2), full, different},
		{reflect.Chan, "identity", c, d, unclear},
		{reflect.Chan, "same alias", []any{c, c}, []any{d, d}, unclear},
		{reflect.Chan, "split", []chan int{c, c}, []chan int{c, d}, different},
		{reflect.Chan, "swapped", []chan int{c, d}, []chan int{d, c}, unclear},
		{reflect.Chan, "split by direction", []any{c, (<-chan int)(c)}, []any{c, (<-chan int)(d)}, different},
		{reflect.Chan, "split by name", []any{c, named(c)}, []any{d, named(c)}, different},
		{reflect.Chan, "key", map[chan int]int{c: 1}, map[chan int]int{c: 1}, equal},
		{reflect.Chan, "key identity", map[chan int]int{c: 1}, map[chan int]int{d: 1}, unclear},
		{reflect.Chan, "key value", map[chan int]int{c: 1}, map[chan int]int{d: 2}, different},
		{reflect.Chan, "key capacity", map[chan int]int{c: 1}, map[chan int]int{make(chan int, 1): 1}, different},
		{reflect.Chan, "nested key", map[any]int{[1]chan int{c}: 1}, map[any]int{[1]chan int{d}: 1}, unclear},
		{reflect.Chan, "nil key", map[chan int]int{nil: 1}, map[chan int]int{d: 1}, different},
		{reflect.Chan, "key alias", []any{c, map[chan int]int{c: 1}}, []any{d, map[chan int]int{make(chan int): 1}}, different},

		{reflect.UnsafePointer, "equal", pa, pa, equal},
		{reflect.UnsafePointer, "nil", unsafe.Pointer(nil), unsafe.Pointer(nil), equal},
		{reflect.UnsafePointer, "one nil", pa, unsafe.Pointer(nil), different},
		{reflect.UnsafePointer, "identity", pa, pb, unclear},
		{reflect.UnsafePointer, "split", []any{pa, pa}, []any{pa, pb}, different},
		{reflect.UnsafePointer, "split from a pointer", []any{&a, pa}, []any{&a, pb}, different},
		{reflect.UnsafePointer, "offset", []any{&pair, unsafe.Pointer(&pair[0])}, []any{&pair, unsafe.Pointer(&pair[1])}, different},
		{reflect.UnsafePointer, "key identity", map[unsafe.Pointer]int{pa: 1}, map[unsafe.Pointer]int{pb: 1}, unclear},
	} {
		seen[tc.kind] = true
		for _, reverse := range []bool{false, true} {
			x, y := tc.x, tc.y
			if reverse {
				x, y = y, x
			}
			match, err := comparePanics(x, y)
			got := different
			if errors.Is(err, errPanicComparison) {
				got = unclear
			} else if match {
				got = equal
			}
			if got != tc.want {
				t.Errorf("%v %s, reverse %t: match %t, %v", tc.kind, tc.name, reverse, match, err)
			}
		}
	}
	for kind := reflect.Invalid + 1; kind <= reflect.UnsafePointer; kind++ {
		if !seen[kind] {
			t.Errorf("no row for %v", kind)
		}
	}
}

// TestVerifyFreshChannel checks that Verify does not blame a reduction for a
// failure that holds a new channel each time.
func TestVerifyFreshChannel(t *testing.T) {
	type failure struct{ done chan int }
	shared := make(chan int)
	for name, tc := range map[string]struct {
		value func() any
		clear bool
	}{
		"fresh":  {func() any { return failure{make(chan int)} }, false},
		"shared": {func() any { return failure{shared} }, true},
	} {
		m := twoWriters()
		m.Check = func(s [2]int) error {
			if s == [2]int{2, 2} {
				panic(tc.value())
			}
			return nil
		}
		_, err := m.Explore(Options{Verify: true})
		if !has[*Failure](err) {
			t.Fatalf("%s: %v", name, err)
		}
		if has[*verificationError](err) == tc.clear || errors.Is(err, errPanicComparison) == tc.clear {
			t.Errorf("%s: %v", name, err)
		}
	}
}

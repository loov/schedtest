package schedtest

import (
	"math/bits"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// TestBitFunctions compares each adapter with a reflective call of the same
// math/bits function.
func TestBitFunctions(t *testing.T) {
	var v Executor
	v.image = &image{modelExecution: &modelExecution{tuples: map[string]int64{}}}
	fns := map[string]any{
		"bits.Len":             bits.Len,
		"bits.Len8":            bits.Len8,
		"bits.Len16":           bits.Len16,
		"bits.Len32":           bits.Len32,
		"bits.Len64":           bits.Len64,
		"bits.OnesCount":       bits.OnesCount,
		"bits.OnesCount8":      bits.OnesCount8,
		"bits.OnesCount16":     bits.OnesCount16,
		"bits.OnesCount32":     bits.OnesCount32,
		"bits.OnesCount64":     bits.OnesCount64,
		"bits.LeadingZeros":    bits.LeadingZeros,
		"bits.LeadingZeros8":   bits.LeadingZeros8,
		"bits.LeadingZeros16":  bits.LeadingZeros16,
		"bits.LeadingZeros32":  bits.LeadingZeros32,
		"bits.LeadingZeros64":  bits.LeadingZeros64,
		"bits.TrailingZeros":   bits.TrailingZeros,
		"bits.TrailingZeros8":  bits.TrailingZeros8,
		"bits.TrailingZeros16": bits.TrailingZeros16,
		"bits.TrailingZeros32": bits.TrailingZeros32,
		"bits.TrailingZeros64": bits.TrailingZeros64,
		"bits.Reverse":         bits.Reverse,
		"bits.Reverse8":        bits.Reverse8,
		"bits.Reverse16":       bits.Reverse16,
		"bits.Reverse32":       bits.Reverse32,
		"bits.Reverse64":       bits.Reverse64,
		"bits.ReverseBytes":    bits.ReverseBytes,
		"bits.ReverseBytes16":  bits.ReverseBytes16,
		"bits.ReverseBytes32":  bits.ReverseBytes32,
		"bits.ReverseBytes64":  bits.ReverseBytes64,
		"bits.RotateLeft":      bits.RotateLeft,
		"bits.RotateLeft8":     bits.RotateLeft8,
		"bits.RotateLeft16":    bits.RotateLeft16,
		"bits.RotateLeft32":    bits.RotateLeft32,
		"bits.RotateLeft64":    bits.RotateLeft64,
		"bits.Add":             bits.Add,
		"bits.Add32":           bits.Add32,
		"bits.Add64":           bits.Add64,
		"bits.Sub":             bits.Sub,
		"bits.Sub32":           bits.Sub32,
		"bits.Sub64":           bits.Sub64,
		"bits.Mul":             bits.Mul,
		"bits.Mul32":           bits.Mul32,
		"bits.Mul64":           bits.Mul64,
		"bits.Div":             bits.Div,
		"bits.Div32":           bits.Div32,
		"bits.Div64":           bits.Div64,
		"bits.Rem":             bits.Rem,
		"bits.Rem32":           bits.Rem32,
		"bits.Rem64":           bits.Rem64,
	}
	if len(fns) != len(bitFunctions) {
		t.Fatalf("%d functions for %d adapters", len(fns), len(bitFunctions))
	}
	for name, adapter := range bitFunctions {
		if fns[name] == nil {
			t.Fatalf("missing math/bits function for %s", name)
		}
		fn := reflect.ValueOf(fns[name])
		for _, args := range [][3]int64{{-3, 5, 0}, {-1, 1, 1}, {0, 0, 1}, {3, 5, 7}} {
			div := strings.HasPrefix(name, "bits.Div")
			rem := strings.HasPrefix(name, "bits.Rem")
			if !div && !rem && args[2] > 1 {
				continue
			}
			if (div || rem) && args[2] == 0 || div && uint64(args[0]) >= uint64(args[2]) {
				want := divideByZero
				if args[2] != 0 {
					want = integerOverflow
				}
				func() {
					defer func() {
						if got := recover(); got != want {
							t.Errorf("%s%v: got %v, want %v", name, args, got, want)
						}
					}()
					adapter.run(&v, words{args[0], args[1], args[2]})
				}()
				continue
			}
			in := make([]reflect.Value, fn.Type().NumIn())
			for i := range in {
				in[i] = reflect.ValueOf(args[i]).Convert(fn.Type().In(i))
			}
			var want []int64
			for _, x := range fn.Call(in) {
				want = append(want, x.Convert(reflect.TypeFor[int64]()).Int())
			}
			var a words
			for i, x := range in {
				a[i] = x.Convert(reflect.TypeFor[int64]()).Int()
			}
			got := []int64{adapter.run(&v, a)}
			if len(want) == 2 {
				got = v.values[got[0]]
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: got %v, want %v", name, got, want)
			}
		}
	}
}

// callLoop calls bits.Len n times inside one scheduling step.
func callLoop(a *Actor, n int) {
	total := 0
	for i := range n {
		total += bits.Len(uint(i))
	}
	a.Step(strconv.Itoa(total & 1))
}

// TestCallAllocations checks that an intrinsic call allocates nothing per
// call. Its argument buffer escaped once through the bits function table
// and cost an allocation for every non-builtin call.
func TestCallAllocations(t *testing.T) {
	allocs := func(setup func(*Scenario)) float64 {
		m, err := Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		return testing.AllocsPerRun(3, func() {
			if _, err := m.Explore(Options{}); err != nil {
				t.Fatal(err)
			}
		})
	}
	base := allocs(func(s *Scenario) { s.Go("", func(a *Actor) { callLoop(a, 10) }) })
	more := allocs(func(s *Scenario) { s.Go("", func(a *Actor) { callLoop(a, 1010) }) })
	if perCall := (more - base) / 1000; perCall > 0.1 {
		t.Errorf("%.2f allocations per call (%v for 10 calls, %v for 1010)", perCall, base, more)
	}
}

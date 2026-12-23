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
	v.image = &image{program: &program{tuples: map[string]int64{}}}
	fns := reflect.ValueOf(map[string]any{
		"Len": bits.Len, "Len8": bits.Len8, "OnesCount64": bits.OnesCount64, "LeadingZeros16": bits.LeadingZeros16,
		"TrailingZeros32": bits.TrailingZeros32, "Reverse8": bits.Reverse8, "ReverseBytes64": bits.ReverseBytes64,
		"RotateLeft16": bits.RotateLeft16, "Add64": bits.Add64, "Sub32": bits.Sub32, "Mul": bits.Mul,
		"Div64": bits.Div64, "Rem32": bits.Rem32,
	})
	args := []int64{-3, 5, 7}
	for _, key := range fns.MapKeys() {
		fn := fns.MapIndex(key).Elem()
		in := make([]reflect.Value, fn.Type().NumIn())
		for i := range in {
			in[i] = reflect.ValueOf(args[i]).Convert(fn.Type().In(i))
		}
		if strings.HasPrefix(key.String(), "Div") {
			in[0] = reflect.Zero(fn.Type().In(0))
		}
		var want []int64
		for _, x := range fn.Call(in) {
			want = append(want, x.Convert(reflect.TypeFor[int64]()).Int())
		}
		var a words
		for i, x := range in {
			a[i] = x.Convert(reflect.TypeFor[int64]()).Int()
		}
		got := []int64{bitFunctions["bits."+key.String()](&v, a)}
		if len(want) == 2 {
			got = v.values[got[0]]
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", key, got, want)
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

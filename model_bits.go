package schedtest

import (
	"math/bits"
	"reflect"
)

// These functions are pure and their arguments and results fit in words.
var bitFunctions = map[string]any{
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

// bits calls a math/bits function and packs multiple results into one
// register.
func (v *Executor) bits(name string, args []int64) int64 {
	fn := reflect.ValueOf(bitFunctions[name])
	var inputs [3]reflect.Value
	for i, x := range args {
		inputs[i] = reflect.ValueOf(x).Convert(fn.Type().In(i))
	}
	results := fn.Call(inputs[:len(args)])
	var out [2]int64
	for i, x := range results {
		out[i] = x.Convert(reflect.TypeFor[int64]()).Int()
	}
	if len(results) == 2 {
		return v.pack(out[:]...)
	}
	return out[0]
}

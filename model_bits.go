package schedtest

import "math/bits"

// These functions are pure and their arguments and results fit in words.
// Functions with two results pack them into one register.
var bitFunctions = map[string]wordFunc{
	"bits.Len":             bits1(bits.Len),
	"bits.Len8":            bits1(bits.Len8),
	"bits.Len16":           bits1(bits.Len16),
	"bits.Len32":           bits1(bits.Len32),
	"bits.Len64":           bits1(bits.Len64),
	"bits.OnesCount":       bits1(bits.OnesCount),
	"bits.OnesCount8":      bits1(bits.OnesCount8),
	"bits.OnesCount16":     bits1(bits.OnesCount16),
	"bits.OnesCount32":     bits1(bits.OnesCount32),
	"bits.OnesCount64":     bits1(bits.OnesCount64),
	"bits.LeadingZeros":    bits1(bits.LeadingZeros),
	"bits.LeadingZeros8":   bits1(bits.LeadingZeros8),
	"bits.LeadingZeros16":  bits1(bits.LeadingZeros16),
	"bits.LeadingZeros32":  bits1(bits.LeadingZeros32),
	"bits.LeadingZeros64":  bits1(bits.LeadingZeros64),
	"bits.TrailingZeros":   bits1(bits.TrailingZeros),
	"bits.TrailingZeros8":  bits1(bits.TrailingZeros8),
	"bits.TrailingZeros16": bits1(bits.TrailingZeros16),
	"bits.TrailingZeros32": bits1(bits.TrailingZeros32),
	"bits.TrailingZeros64": bits1(bits.TrailingZeros64),
	"bits.Reverse":         bits1(bits.Reverse),
	"bits.Reverse8":        bits1(bits.Reverse8),
	"bits.Reverse16":       bits1(bits.Reverse16),
	"bits.Reverse32":       bits1(bits.Reverse32),
	"bits.Reverse64":       bits1(bits.Reverse64),
	"bits.ReverseBytes":    bits1(bits.ReverseBytes),
	"bits.ReverseBytes16":  bits1(bits.ReverseBytes16),
	"bits.ReverseBytes32":  bits1(bits.ReverseBytes32),
	"bits.ReverseBytes64":  bits1(bits.ReverseBytes64),
	"bits.RotateLeft":      bitsRotate(bits.RotateLeft),
	"bits.RotateLeft8":     bitsRotate(bits.RotateLeft8),
	"bits.RotateLeft16":    bitsRotate(bits.RotateLeft16),
	"bits.RotateLeft32":    bitsRotate(bits.RotateLeft32),
	"bits.RotateLeft64":    bitsRotate(bits.RotateLeft64),
	"bits.Add":             bits3(bits.Add),
	"bits.Add32":           bits3(bits.Add32),
	"bits.Add64":           bits3(bits.Add64),
	"bits.Sub":             bits3(bits.Sub),
	"bits.Sub32":           bits3(bits.Sub32),
	"bits.Sub64":           bits3(bits.Sub64),
	"bits.Mul":             bits2(bits.Mul),
	"bits.Mul32":           bits2(bits.Mul32),
	"bits.Mul64":           bits2(bits.Mul64),
	"bits.Div":             bitsDiv(bits.Div),
	"bits.Div32":           bitsDiv(bits.Div32),
	"bits.Div64":           bitsDiv(bits.Div64),
	"bits.Rem":             bitsRem(bits.Rem),
	"bits.Rem32":           bitsRem(bits.Rem32),
	"bits.Rem64":           bitsRem(bits.Rem64),
}

// word lists the integer types math/bits uses for arguments and results.
type word interface {
	~int | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

func bits1[T, R word](f func(T) R) wordFunc {
	return func(_ *Executor, a words) int64 { return int64(f(T(a[0]))) }
}

func bitsRotate[T word](f func(T, int) T) wordFunc {
	return func(_ *Executor, a words) int64 { return int64(f(T(a[0]), int(a[1]))) }
}

func bits2[T word](f func(T, T) (T, T)) wordFunc {
	return func(v *Executor, a words) int64 {
		x, y := f(T(a[0]), T(a[1]))
		return v.pack(int64(x), int64(y))
	}
}

func bits3[T word](f func(T, T, T) (T, T)) wordFunc {
	return func(v *Executor, a words) int64 {
		x, y := f(T(a[0]), T(a[1]), T(a[2]))
		return v.pack(int64(x), int64(y))
	}
}

func bitsDiv[T word](f func(T, T, T) (T, T)) wordFunc {
	return func(v *Executor, a words) int64 {
		hi, lo, y := T(a[0]), T(a[1]), T(a[2])
		if y == 0 {
			panic(divideByZero)
		}
		if hi >= y {
			panic(integerOverflow)
		}
		q, r := f(hi, lo, y)
		return v.pack(int64(q), int64(r))
	}
}

func bitsRem[T word](f func(T, T, T) T) wordFunc {
	return func(_ *Executor, a words) int64 {
		if T(a[2]) == 0 {
			panic(divideByZero)
		}
		return int64(f(T(a[0]), T(a[1]), T(a[2])))
	}
}

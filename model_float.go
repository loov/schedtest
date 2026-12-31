package schedtest

import (
	"go/constant"
	"go/token"
	"go/types"
	"math"

	"github.com/loov/schedtest/internal/modelruntime"
)

var floatFunctions = map[string]wordOperation{
	"math.NaN": {total, func(_ *executor, _ words) int64 { return floatWord(types.Float64, math.NaN()) }},
	"math.Inf": {total, func(_ *executor, a words) int64 { return floatWord(types.Float64, math.Inf(int(a[0]))) }},
	"math.Copysign": {total, func(_ *executor, a words) int64 {
		x, y := floatValue(types.Float64, a[0]), floatValue(types.Float64, a[1])
		return floatWord(types.Float64, math.Copysign(x, y))
	}},
}

// Store floats by their bits. Complex numbers use an interned pair of
// component words, with zero reserved for the zero-initialized value.
func floatWord(k types.BasicKind, f float64) int64 {
	if k == types.Float32 || k == types.Complex64 {
		return int64(math.Float32bits(float32(f)))
	}
	return int64(math.Float64bits(f))
}

func floatValue(k types.BasicKind, w int64) float64 {
	if k == types.Float32 || k == types.Complex64 {
		return float64(math.Float32frombits(uint32(w)))
	}
	return math.Float64frombits(uint64(w))
}

func (p *modelExecution) pairWord(r, i int64) int64 {
	if r == 0 && i == 0 {
		return 0
	}
	return p.pack(r, i)
}

func (p *modelExecution) complexWord(k types.BasicKind, z complex128) int64 {
	return p.pairWord(floatWord(k, real(z)), floatWord(k, imag(z)))
}

func (p *modelExecution) complexValue(k types.BasicKind, w int64) complex128 {
	if w == 0 {
		return 0
	}
	z := p.values[w]
	return complex(floatValue(k, z[0]), floatValue(k, z[1]))
}

func (p *modelExecution) numberConstant(k types.BasicKind, c constant.Value) int64 {
	part := func(x constant.Value) int64 {
		if k == types.Float32 || k == types.Complex64 {
			f, _ := constant.Float32Val(x)
			return int64(math.Float32bits(f))
		}
		f, _ := constant.Float64Val(x)
		return int64(math.Float64bits(f))
	}
	if k == types.Complex64 || k == types.Complex128 {
		return p.pairWord(part(constant.Real(c)), part(constant.Imag(c)))
	}
	return part(constant.Real(c))
}

func arithmetic[T float32 | float64 | complex64 | complex128](op token.Token, x, y T) T {
	switch op {
	case token.ADD:
		return x + y
	case token.SUB:
		return x - y
	case token.MUL:
		return x * y
	case token.QUO:
		return x / y
	}
	panic(modelruntime.Limitation("invalid floating-point operation"))
}

func (p *modelExecution) numberBinary(k types.BasicKind, op token.Token, x, y int64) int64 {
	if k == types.Complex64 || k == types.Complex128 {
		a, b := p.complexValue(k, x), p.complexValue(k, y)
		if op == token.EQL || op == token.NEQ {
			return boolWord((a == b) == (op == token.EQL))
		}
		if k == types.Complex64 {
			return p.complexWord(k, complex128(arithmetic(op, complex64(a), complex64(b))))
		}
		return p.complexWord(k, arithmetic(op, a, b))
	}
	a, b := floatValue(k, x), floatValue(k, y)
	switch op {
	case token.EQL:
		return boolWord(a == b)
	case token.NEQ:
		return boolWord(a != b)
	case token.LSS:
		return boolWord(a < b)
	case token.LEQ:
		return boolWord(a <= b)
	case token.GTR:
		return boolWord(a > b)
	case token.GEQ:
		return boolWord(a >= b)
	}
	if k == types.Float32 {
		return floatWord(k, float64(arithmetic(op, float32(a), float32(b))))
	}
	return floatWord(k, arithmetic(op, a, b))
}

func (p *modelExecution) convertNumber(from, to *types.Basic, x int64) int64 {
	if from.Info()&types.IsComplex != 0 {
		return p.complexWord(to.Kind(), p.complexValue(from.Kind(), x))
	}
	if from.Info()&types.IsFloat != 0 {
		f := floatValue(from.Kind(), x)
		if to.Info()&types.IsFloat != 0 {
			return floatWord(to.Kind(), f)
		}
		switch to.Kind() {
		case types.Uint64:
			return int64(uint64(f))
		case types.Uint, types.Uintptr:
			return int64(uint(f))
		case types.Uint32:
			return int64(uint32(f))
		case types.Int32:
			return int64(int32(f))
		case types.Int:
			return int64(int(f))
		case types.Int8:
			return int64(int8(f))
		case types.Uint8:
			return int64(uint8(f))
		case types.Int16:
			return int64(int16(f))
		case types.Uint16:
			return int64(uint16(f))
		}
		return int64(f)
	}
	if to.Kind() == types.Float32 {
		if from.Info()&types.IsUnsigned != 0 {
			return int64(math.Float32bits(float32(uint64(x))))
		}
		return int64(math.Float32bits(float32(x)))
	}
	if from.Info()&types.IsUnsigned != 0 {
		return floatWord(to.Kind(), float64(uint64(x)))
	}
	return floatWord(to.Kind(), float64(x))
}

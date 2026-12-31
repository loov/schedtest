package schedtest

import (
	"fmt"
	"go/types"
	"math"
	"math/bits"
	"runtime"
	"unicode/utf8"

	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

func isText(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsString != 0
}

// A well-typed conversion between a slice and a string uses elements
// with underlying type byte or rune, including named element types.
func textSliceConversion(c *ssa.Convert) bool {
	_, from := c.X.Type().Underlying().(*types.Slice)
	_, to := c.Type().Underlying().(*types.Slice)
	return isText(c.Type()) && from || isText(c.X.Type()) && to
}

func (p *modelExecution) runeString(x int64) int64 {
	if x < 0 || x > utf8.MaxRune {
		x = utf8.RuneError
	}
	return p.str(string(rune(x)))
}

func (v *executor) convertText(i *ssa.Convert) int64 {
	if isText(i.Type()) {
		slice, ok := i.X.Type().Underlying().(*types.Slice)
		if !ok {
			return v.runeString(v.eval(i.X))
		}
		base, n, _, _ := v.slice(i.X)
		if slice.Elem().Underlying().(*types.Basic).Kind() == types.Int32 {
			r := make([]rune, n)
			for j := range n {
				r[j] = rune(v.Load(base + j))
			}
			return v.str(string(r))
		}
		b := make([]byte, n)
		for j := range n {
			b[j] = byte(v.Load(base + j))
		}
		if id, ok := v.strings[string(b)]; ok {
			return id
		}
		return v.str(string(b))
	}
	elem := i.Type().Underlying().(*types.Slice).Elem()
	text := v.text[v.eval(i.X)]
	n := int64(len(text))
	var base int64
	if elem.Underlying().(*types.Basic).Kind() == types.Int32 {
		n = int64(utf8.RuneCountInString(text))
		base = v.allocateSlice(n, elem)
		j := base
		for _, r := range text {
			v.Store(j, int64(r))
			j++
		}
	} else {
		base = v.bytes(text, elem)
	}
	return v.pack(base, n, n)
}

func (v *executor) bytes(text string, elem types.Type) int64 {
	base := v.allocateSlice(int64(len(text)), elem)
	for i := 0; i < len(text); i++ {
		v.Store(base+int64(i), int64(text[i]))
	}
	return base
}

// Only expose typed elements of a single tracked allocation. This excludes
// reinterpretation, stack pointers and manufactured addresses. Nested
// arrays count as one run of their innermost matching element.
func (v *executor) unsafeSlice(x ssa.Value, n int64) int64 {
	base := v.eval(x)
	if n < 0 || n > math.MaxInt {
		panic(search.RuntimeError("runtime error: unsafe.Slice: len out of range"))
	}
	if base == 0 {
		if n > 0 {
			panic(search.RuntimeError("runtime error: unsafe.Slice: ptr is nil and len is not zero"))
		}
		return 0
	}
	if base == -1 && n == 0 {
		return v.pack(base, 0, 0)
	}
	elem := x.Type().Underlying().(*types.Pointer).Elem()
	bytes := gcSizes.Sizeof(elem)
	// Tracked Go allocations start beyond the first heap page. The
	// runtime's smaller minLegalPointer also allows non-Go addresses.
	const pageSize = 1 << 13 // internal/runtime/gc.PageShift
	hi, span := bits.Mul(uint(n), uint(bytes))
	if hi != 0 || span > ^uint(pageSize-1) {
		panic(search.RuntimeError("runtime error: unsafe.Slice: len out of range"))
	}
	if bytes == 0 {
		panic(modelruntime.Limitation("unsafe.Slice of zero-size elements is unsupported"))
	}
	if obj := v.objectAt(base); obj != nil {
		t := obj.elem
		for !types.Identical(t, elem) {
			arr, ok := t.Underlying().(*types.Array)
			if !ok {
				panic(modelruntime.Limitation("unsafe.Slice element type " + elem.String() + " differs from the allocation's " + obj.elem.String()))
			}
			t = arr.Elem()
		}
		size := width(elem)
		if (base-obj.base)%size != 0 {
			panic(modelruntime.Limitation("unsafe.Slice pointer is not at an element boundary"))
		}
		if n > (obj.base+obj.size-base)/size {
			if span > math.MaxInt {
				panic(modelruntime.Limitation("unsafe.Slice overflow depends on the native address"))
			}
			panic(fmt.Sprintf("unsafe.Slice length %d runs past the end of the allocation", n))
		}
		if n == 0 {
			// Like a slice expression, an empty slice drops the address.
			base = -1
		}
		return v.pack(base, n, n)
	}
	panic(modelruntime.Limitation("unsafe.Slice outside a modeled allocation"))
}

// gcSizes gives int, uint and pointers the width they have in the test
// binary, so constants and arithmetic match the native runner.
var gcSizes = types.SizesFor("gc", runtime.GOARCH)

package schedtest

import (
	"fmt"
	"go/types"
	"runtime"

	"golang.org/x/tools/go/ssa"
)

func isText(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsString != 0
}
func byteSlice(t types.Type) bool {
	s, ok := t.Underlying().(*types.Slice)
	return ok && types.Identical(s.Elem(), types.Typ[types.Byte])
}
func byteConversion(c *ssa.Convert) bool {
	return isText(c.Type()) && byteSlice(c.X.Type()) || isText(c.X.Type()) && byteSlice(c.Type())
}
func (v *Executor) bytes(text string) int64 {
	base := v.allocate(int64(len(text)), types.Typ[types.Byte])
	for i := 0; i < len(text); i++ {
		v.Store(base+int64(i), int64(text[i]))
	}
	return base
}

// Only expose typed elements of a single tracked allocation. This excludes
// reinterpretation, stack pointers and manufactured addresses. Nested
// arrays count as one run of their innermost matching element.
func (v *Executor) unsafeSlice(x ssa.Value, n int64) int64 {
	base := v.eval(x)
	if n < 0 {
		panic(runtimeError("runtime error: unsafe.Slice: len out of range"))
	}
	if base == 0 {
		if n > 0 {
			panic(runtimeError("runtime error: unsafe.Slice: ptr is nil and len is not zero"))
		}
		return 0
	}
	if base == -1 && n == 0 {
		return v.pack(base, 0, 0)
	}
	elem := x.Type().Underlying().(*types.Pointer).Elem()
	if gcSizes.Sizeof(elem) == 0 {
		panic(limitation("unsafe.Slice of zero-size elements is unsupported"))
	}
	for _, obj := range v.objects {
		if base < obj.base || base >= obj.base+obj.size {
			continue
		}
		t := obj.elem
		for !types.Identical(t, elem) {
			arr, ok := t.Underlying().(*types.Array)
			if !ok {
				panic(limitation("unsafe.Slice element type " + elem.String() + " differs from the allocation's " + obj.elem.String()))
			}
			t = arr.Elem()
		}
		size := width(elem)
		if (base-obj.base)%size != 0 {
			panic(limitation("unsafe.Slice pointer is not at an element boundary"))
		}
		if n > (obj.base+obj.size-base)/size {
			panic(fmt.Sprintf("unsafe.Slice length %d runs past the end of the allocation", n))
		}
		if n == 0 {
			// Like a slice expression, an empty slice drops the address.
			base = -1
		}
		return v.pack(base, n, n)
	}
	panic(limitation("unsafe.Slice outside a modeled allocation"))
}

// gcSizes gives int, uint and pointers the width they have in the test
// binary, so constants and arithmetic match the native runner.
var gcSizes = types.SizesFor("gc", runtime.GOARCH)

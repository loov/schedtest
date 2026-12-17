package schedtest

import (
	"go/types"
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
// reinterpretation, stack pointers and manufactured addresses.
func (v *Executor) unsafeSlice(x ssa.Value, n int64) int64 {
	base := v.eval(x)
	if n < 0 {
		panic("negative unsafe.Slice length")
	}
	if base == 0 && n == 0 {
		return 0
	}
	if base == -1 && n == 0 {
		return v.pack(base, 0, 0)
	}
	elem := x.Type().Underlying().(*types.Pointer).Elem()
	for _, obj := range v.objects {
		if base < obj.base || base >= obj.base+obj.size {
			continue
		}
		t := obj.elem
		if arr, ok := t.Underlying().(*types.Array); ok {
			t = arr.Elem()
		}
		size := width(elem)
		if !types.Identical(t, elem) || (base-obj.base)%size != 0 || n > (obj.base+obj.size-base)/size {
			break
		}
		return v.pack(base, n, n)
	}
	panic("unsafe.Slice outside a modeled allocation")
}

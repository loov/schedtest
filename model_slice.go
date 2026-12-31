package schedtest

import (
	"go/ast"
	"go/types"
	"math"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/modelruntime"
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

func (v *executor) growSlice(_ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
	base, n, capacity, size := v.slice(c.Args[0])
	if a[1] < 0 {
		panic(libraryPanic("cannot be negative"))
	}
	if a[1] <= capacity-n {
		return a[0], finished
	}
	elem := c.Args[0].Type().Underlying().(*types.Slice).Elem()
	if a[1] > math.MaxInt-n || makeOverflow(n+a[1], gcSizes.Sizeof(elem), 0) {
		// Instrumentation disables the compiler's append-of-make rewrite.
		// Grow then allocates the missing elements before the append.
		if gosource.Instrumented() {
			missing := a[1] - (capacity - n)
			checkMakeSlice(missing, missing, elem)
		}
		panic(search.RuntimeError("runtime error: growslice: len out of range"))
	}
	if size == 0 {
		return v.zeroSizeSlice(elem, n, n+a[1]), finished
	}
	if n+a[1] > maxWords/size {
		panic(modelruntime.Limitation("slices.Grow exceeds model allocation limit"))
	}
	grown := max(n+a[1], min(2*capacity, maxWords/size))
	addr := v.allocateSlice(grown*size, elem)
	for j := range capacity * size {
		v.Store(addr+j, v.Load(base+j))
	}
	return v.pack(addr, n, grown), finished
}

func (v *executor) containsElement(_ behavior, c *ssa.CallCommon, a words) (int64, outcome) {
	base, n, _, _ := v.slice(c.Args[0])
	for j := range n {
		if v.Load(base+j) == a[1] {
			return 1, finished
		}
	}
	return 0, finished
}

func makeOverflow(n, size, header int64) bool {
	return n < 0 || n > modelruntime.MaxElements(size, header)
}

// appendOfMake returns s when the compiler fuses append(s, make([]T, n)...)
// into growslice. Like cmd/compile, only fuse a dynamic length when
// converting it to uint cannot truncate a positive value.
// A named temporary or explicit capacity can have the same SSA operands.
func appendOfMake(m *ssa.MakeSlice) ssa.Value {
	if _, constant := m.Len.(*ssa.Const); !constant && gcSizes.Sizeof(m.Len.Type()) > gcSizes.Sizeof(types.Typ[types.Uint]) {
		return nil
	}
	body := m.Parent().Syntax()
	if body == nil || gosource.Instrumented() {
		return nil
	}
	for node := range ast.Preorder(body) {
		a, ok := node.(*ast.CallExpr)
		if !ok || !a.Ellipsis.IsValid() || len(a.Args) != 2 {
			continue
		}
		mk, ok := ast.Unparen(a.Args[1]).(*ast.CallExpr)
		if !ok || mk.Lparen != m.Pos() || len(mk.Args) != 2 {
			continue
		}
		for _, ins := range m.Block().Instrs {
			if call, ok := ins.(*ssa.Call); ok && call.Pos() == a.Lparen {
				fn, ok := call.Call.Value.(*ssa.Builtin)
				// A fused map assignment evaluates the make first.
				if ok && fn.Name() == "append" && mapAppendRead(call) == nil {
					return call.Call.Args[0]
				}
			}
		}
	}
	return nil
}

func checkMakeSlice(n, c int64, elem types.Type) {
	if fault := makeSliceFault(n, c, gcSizes.Sizeof(elem)); fault != "" {
		panic(fault)
	}
}

func makeSliceFault(n, c, size int64) search.RuntimeError {
	if makeOverflow(n, size, 0) {
		return "runtime error: makeslice: len out of range"
	}
	if n > c || makeOverflow(c, size, 0) {
		return "runtime error: makeslice: cap out of range"
	}
	return ""
}

// A zero-size element still needs a model address, but the same storage
// can serve every index. In particular, len and cap can reach MaxInt.
func sliceStride(elem types.Type) int64 {
	if zeroSize(elem) {
		return 0
	}
	return width(elem)
}

// Only arrays and structs can occupy zero bytes. Asking go/types for
// the exact size allocates field offsets on every struct access.
func zeroSize(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Array:
		return u.Len() == 0 || zeroSize(u.Elem())
	case *types.Struct:
		for i := range u.NumFields() {
			if !zeroSize(u.Field(i).Type()) {
				return false
			}
		}
		return true
	}
	return false
}

func (v *executor) zeroSizeSlice(elem types.Type, n, c int64) int64 {
	base := int64(-1)
	if c > 0 {
		base = v.allocate(width(elem), elem)
	}
	return v.pack(base, n, c)
}

// slice decodes a slice into its base address, length, capacity and element
// width.
func (v *executor) slice(x ssa.Value) (base, n, c, size int64) {
	id := v.eval(x)
	switch t := x.Type().Underlying().(type) {
	case *types.Pointer:
		arr := t.Elem().Underlying().(*types.Array)
		if id == 0 {
			panic(nilDereference)
		}
		return id, arr.Len(), arr.Len(), sliceStride(arr.Elem())
	case *types.Slice:
		size = sliceStride(t.Elem())
		if id == 0 {
			return
		}
		d := v.values[id]
		return d[0], d[1], d[2], size
	}
	panic(modelruntime.Limitation("internal error: expected slice or pointer to array"))
}

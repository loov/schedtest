package schedtest

import (
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// atomicName maps functions and methods to the same operation. The suffix
// tells the interpreter how wide the value is and whether to trace it.
func atomicName(fn *ssa.Function) string {
	name := fn.Name()
	if r := fn.Signature.Recv(); r != nil {
		t, ok := r.Type().(*types.Pointer)
		if !ok {
			return ""
		}
		name += t.Elem().(*types.Named).Obj().Name()
	}
	for _, op := range []string{"Load", "Store", "Swap", "CompareAndSwap", "Add", "And", "Or"} {
		if typ, ok := strings.CutPrefix(name, op); ok {
			switch typ {
			case "Int32", "Uint32", "Int64", "Uint64", "Uintptr", "Bool", "Pointer", "Value":
				return "atomic." + name
			}
		}
	}
	return ""
}

// counterName runs the methods of a sync.Counter over an integer as an
// atomic add and load. Floating-point counters can accumulate in an
// order other than the order of the calls.
func counterName(fn *ssa.Function) string {
	r := fn.Signature.Recv()
	if r == nil {
		return ""
	}
	t, ok := r.Type().(*types.Pointer)
	if !ok || special(t.Elem()) != "sync.Counter" {
		return ""
	}
	args := types.Unalias(t.Elem()).(*types.Named).TypeArgs()
	if args.Len() != 1 || args.At(0).Underlying().(*types.Basic).Info()&types.IsInteger == 0 {
		return ""
	}
	switch fn.Name() {
	case "Add":
		return "atomic.AddCounter"
	case "Value":
		return "atomic.LoadCounter"
	}
	return ""
}

// atomic parks before the operation.
func (v *Executor) atomic(how behavior, name string, a words) (int64, outcome) {
	if how == parks && v.park(name, 1) {
		return 0, stopped
	}
	addr := a[0]
	if strings.HasPrefix(name, "atomic.Store") && name != "atomic.StoreValue" {
		v.Store(addr, atomicWord(name, a[1]))
		return 0, finished
	}
	if strings.HasPrefix(name, "atomic.Load") {
		return v.Load(addr), finished
	}
	var old int64
	if strings.HasSuffix(name, "Value") {
		verb := "store"
		switch name {
		case "atomic.SwapValue":
			verb = "swap"
		case "atomic.CompareAndSwapValue":
			verb = "compare and swap"
		}
		newValue := a[1]
		if name == "atomic.CompareAndSwapValue" {
			newValue = a[2]
		}
		if newValue == 0 {
			panic(libraryPanic("sync/atomic: " + verb + " of nil value into Value"))
		}
		typ := v.dynamicType(newValue)
		if name == "atomic.CompareAndSwapValue" && a[1] != 0 && !types.Identical(v.dynamicType(a[1]), typ) {
			panic(libraryPanic("sync/atomic: compare and swap of inconsistently typed values"))
		}
		old = v.Load(addr)
		if old != 0 && !types.Identical(v.dynamicType(old), typ) {
			panic(libraryPanic("sync/atomic: " + verb + " of inconsistently typed value into Value"))
		}
	} else {
		old = v.Load(addr)
	}
	x := a[1]
	result := old
	switch {
	case strings.HasPrefix(name, "atomic.CompareAndSwapValue"):
		if !v.equalWords(old, x) {
			return 0, finished
		}
		x, result = a[2], 1
	case strings.HasPrefix(name, "atomic.CompareAndSwap"):
		if old != x {
			return 0, finished
		}
		x, result = a[2], 1
	case strings.HasPrefix(name, "atomic.Store"):
		result = 0
	case strings.HasPrefix(name, "atomic.Add"):
		x += old
	case strings.HasPrefix(name, "atomic.And"):
		x &= old
	case strings.HasPrefix(name, "atomic.Or"):
		x |= old
	}
	x = atomicWord(name, x)
	if strings.HasPrefix(name, "atomic.Add") {
		result = x
	}
	v.Store(addr, x)
	return result, finished
}

// atomicWord applies the signed or unsigned truncation required by a 32-bit
// atomic, which Uintptr is on a 32-bit target.
func atomicWord(name string, x int64) int64 {
	if strings.HasSuffix(name, "Int32") {
		return int64(int32(x))
	}
	if strings.HasSuffix(name, "Uint32") {
		return int64(uint32(x))
	}
	if strings.HasSuffix(name, "Uintptr") {
		return int64(uint(x))
	}
	return x
}

package model

import (
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Use one operation for both atomic.AddUint32 and (*atomic.Uint32).Add.
// The suffix determines the word width and whether the GC must trace it.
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
			case "Int32", "Uint32", "Int64", "Uint64", "Uintptr", "Bool", "Pointer":
				return "atomic." + name
			}
		}
	}
	return ""
}

func (v *vm) atomic(name string, a []word) (word, bool) {
	if !v.setup && !v.check && v.park(name, 1) {
		return 0, true
	}
	addr := a[0]
	old := v.get(addr)
	if strings.HasPrefix(name, "atomic.Load") {
		return old, false
	}
	x := a[1]
	result := old
	switch {
	case strings.HasPrefix(name, "atomic.CompareAndSwap"):
		if old != x {
			return 0, false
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
	if strings.HasSuffix(name, "Int32") {
		x = word(int32(x))
	}
	if strings.HasSuffix(name, "Uint32") {
		x = word(uint32(x))
	}
	if strings.HasPrefix(name, "atomic.Add") {
		result = x
	}
	v.put(addr, x)
	return result, false
}
